// Headless-Chrome acceptance for the M8 frontend (hash router + ES modules).
// Logs in through the API, injects the token, then walks every route and
// reports what actually rendered plus any console error or failed request.
//
// No dependencies: Node 22+ ships fetch and WebSocket, which is all CDP needs.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9321;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new",
    "--disable-gpu",
    "--no-first-run",
    "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required",
    "--disable-application-cache",
    "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m8-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try {
        version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json();
        break;
      } catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const problems = [];
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
        return;
      }
      if (msg.method === "Runtime.exceptionThrown") {
        const d = msg.params.exceptionDetails;
        problems.push("exception: " + (d.exception && (d.exception.description || d.exception.value) || d.text));
      }
      if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
        problems.push("console: " + msg.params.args.map((a) => a.value || a.description || a.type).join(" "));
      }
      if (msg.method === "Network.loadingFailed" && !msg.params.errorText.includes("ERR_ABORTED")) {
        problems.push("request failed: " + msg.params.errorText);
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params }));
    });

    const evalJS = async (expression) => {
      const out = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text + " " + JSON.stringify(out.exceptionDetails.exception || {}));
      return out.result.value;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Network.enable");
    await sleep(1500);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return "login-failed:" + JSON.stringify(d);
    })()`);
    console.log("login:", boot);
    if (boot !== "token-ok") throw new Error("cannot log in");

    await evalJS(`location.href = ${JSON.stringify(APP)}`);
    await sleep(2500);

    const shell = await evalJS(`(() => ({
      hasApp: !!document.getElementById("app"),
      loggedIn: !document.getElementById("app").classList.contains("hide"),
      nav: [...document.querySelectorAll("#nav a")].map((a) => a.dataset.tab),
      ver: (document.getElementById("ver") || {}).textContent || "",
    }))()`);
    console.log("shell:", JSON.stringify(shell));

    const routes = ["overview", "live", "playback", "events", "cameras", "settings"];
    for (const route of routes) {
      await evalJS(`location.hash = "#/${route}"`);
      // Overview waits on /api/storage + /api/events; poll for the shell instead of
      // guessing a sleep, otherwise a slow link samples the skeleton.
      for (let i = 0; i < 40; i++) {
        if (await evalJS(`!!document.querySelector("#view .page-head")`)) break;
        await sleep(200);
      }
      await sleep(route === "live" ? 6500 : 1200);
      const r = await evalJS(`(() => {
        const view = document.getElementById("view");
        const active = (document.querySelector("#nav a.on") || {}).dataset || {};
        const videos = [...document.querySelectorAll("#view video")];
        return {
          route: ${JSON.stringify(route)},
          active: active.tab || "",
          nodes: view ? view.querySelectorAll("*").length : 0,
          text: view ? view.textContent.trim().length : 0,
          cards: view ? view.querySelectorAll(".card").length : 0,
          detail: videos.map((v) => ({ src: (v.currentSrc || "").split("?")[0].split("/").pop(), rs: v.readyState, t: Math.round(v.currentTime * 10) / 10, err: v.error ? v.error.code : 0, w: v.videoWidth })),
          videos: videos.length,
          playing: videos.filter((v) => v.readyState > 2 && v.currentTime > 0).length,
          canvas: view ? view.querySelectorAll("canvas").length : 0,
          imgs: view ? [...view.querySelectorAll("img")].filter((i) => i.naturalWidth > 0).length : 0,
          toasts: document.querySelectorAll("#toasts .toast").length,
          modal: !!document.querySelector("#modalHost .modal"),
        };
      })()`);
      console.log(JSON.stringify(r));
    }

    // deep link + modal checks
    await evalJS(`location.hash = "#/events"`);
    await sleep(1500);
    const deep = await evalJS(`(async () => {
      const r = await fetch("/api/events?limit=1", { headers: { Authorization: "Bearer " + localStorage.getItem("kanjia_token") } });
      const d = await r.json();
      const ev = (d.events || [])[0];
      if (!ev) return "no events";
      location.hash = "#/events?id=" + ev.id;
      await new Promise((res) => setTimeout(res, 2500));
      return { modal: !!document.querySelector("#modalHost .modal"), id: ev.id };
    })()`);
    console.log("deep link:", JSON.stringify(deep));

    console.log("problems:", problems.length);
    for (const p of problems.slice(0, 15)) console.log("  - " + p);
    ws.close();
  } finally {
    chrome.kill();
  }
}

main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
