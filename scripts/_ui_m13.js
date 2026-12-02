// Headless-Chrome acceptance for M13: per-camera detection switches and the
// playback detection index (ribbon + thumbnail list + jump).
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9337;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m13-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  const fails = [];
  const ok = (name, cond, detail) => {
    console.log((cond ? "ok   " : "FAIL ") + name + (detail === undefined ? "" : "  " + JSON.stringify(detail)));
    if (!cond) fails.push(name);
  };

  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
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
        problems.push("exception: " + ((d.exception && (d.exception.description || d.exception.value)) || d.text));
      }
      if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
        problems.push("console: " + msg.params.args.map((a) => a.value || a.description || a.type).join(" "));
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
    const until = async (expr, tries = 60, gap = 250) => {
      for (let i = 0; i < tries; i++) {
        const v = await evalJS(expr).catch(() => null);
        if (v) return v;
        await sleep(gap);
      }
      return null;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await sleep(800);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return d.error || "no-token";
    })()`);
    ok("login", boot === "token-ok", boot);

    // ---- cameras: per-camera switches --------------------------------------
    await evalJS(`location.hash = "#/cameras"; location.reload(); "go"`);
    await sleep(1500);
    const camReady = await until(`document.querySelectorAll("[data-cam-motion]").length ? 1 : 0`);
    ok("camera switches render", !!camReady);
    const camShape = await evalJS(`(() => ({
      motion: document.querySelectorAll("[data-cam-motion]").length,
      ai: document.querySelectorAll("[data-cam-ai]").length,
      first: (document.querySelector("[data-cam-motion]") || {}).value,
    }))()`);
    ok("camera switch shape", camShape.motion >= 1 && camShape.ai === camShape.motion, camShape);

    const toggled = await evalJS(`(async () => {
      const sel = document.querySelector("[data-cam-motion]");
      sel.value = "off";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
      for (let i = 0; i < 30; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const again = document.querySelector("[data-cam-motion]");
        if (again && again.value === "off") return again.value;
      }
      return "";
    })()`);
    ok("camera switch persists", toggled === "off", toggled);

    const reverted = await evalJS(`(async () => {
      const sel = document.querySelector("[data-cam-motion]");
      sel.value = "inherit";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
      for (let i = 0; i < 30; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const again = document.querySelector("[data-cam-motion]");
        if (again && again.value === "inherit") return again.value;
      }
      return "";
    })()`);
    ok("camera switch reverts to inherit", reverted === "inherit", reverted);

    // ---- playback: detection index ----------------------------------------
    await evalJS(`location.hash = "#/playback"; location.reload(); "go"`);
    await sleep(1800);
    const pbReady = await until(`document.querySelector("#pbTabs [data-tab=\\"detect\\"]") ? 1 : 0`);
    ok("playback renders", !!pbReady);
    if (!pbReady) {
      const diag = await evalJS(`({ hash: location.hash, ready: document.readyState,
        view: (document.getElementById("view") || {}).innerHTML ? document.getElementById("view").innerHTML.slice(0, 160) : "no view",
        text: document.body.innerText.slice(0, 160) })`).catch((e) => String(e));
      console.log("diag", JSON.stringify(diag));
    }

    await evalJS(`document.querySelector('#pbTabs [data-tab="detect"]').click(); "clicked"`);
    const info = await until(`(() => {
      const t = (document.getElementById("pbDetInfo") || {}).textContent || "";
      return /次检测|没有检测记录/.test(t) ? t : null;
    })()`, 60, 400);
    ok("detection index loads", !!info, info);

    const detShape = await evalJS(`(() => {
      const c = document.getElementById("pbDetStrip");
      let painted = 0;
      if (c) {
        const g = c.getContext("2d");
        const d = g.getImageData(0, 0, c.width, c.height).data;
        for (let i = 3; i < d.length; i += 4) if (d[i] > 0) painted++;
      }
      return {
        chips: document.querySelectorAll("#pbDetTypes .chip-btn").length,
        painted,
        items: document.querySelectorAll("#pbDetList .det-item").length,
        paneVisible: !document.getElementById("pbPaneDetect").classList.contains("hide"),
        segsHidden: document.getElementById("pbPaneSegs").classList.contains("hide"),
      };
    })()`);
    ok("detection pane shape", detShape.paneVisible && detShape.segsHidden && detShape.chips === 5, detShape);
    ok("detection ribbon painted", detShape.painted > 200, detShape.painted);
    ok("detection list filled", detShape.items >= 1, detShape.items);

    const before = await evalJS(`(document.getElementById("pbClock") || {}).textContent`);
    const jumped = await evalJS(`(async () => {
      const item = document.querySelector("#pbDetList .det-item");
      if (!item) return null;
      item.click();
      for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const t = (document.getElementById("pbClock") || {}).textContent;
        if (t && t !== ${JSON.stringify(before)}) return t;
      }
      return null;
    })()`);
    ok("detection jumps playback", !!jumped && jumped !== before, { before, after: jumped });

    const typeFilter = await evalJS(`(async () => {
      const chip = document.querySelector('#pbDetTypes [data-det-type="person"]');
      if (!chip) return null;
      chip.click();
      for (let i = 0; i < 30; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const t = (document.getElementById("pbDetInfo") || {}).textContent || "";
        if (/次检测|没有检测记录/.test(t)) return { text: t, on: chip.classList.contains("on") };
      }
      return null;
    })()`);
    ok("detection type filter works", !!typeFilter && typeFilter.on === true, typeFilter);

    ok("no page errors", problems.length === 0, problems.slice(0, 3));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }

  console.log(fails.length ? `\n${fails.length} failure(s): ${fails.join(", ")}` : "\nall M13 UI checks passed");
  process.exit(fails.length ? 1 : 0);
}

main().catch((e) => { console.error("fatal:", e.message); process.exit(2); });
