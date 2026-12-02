// Headless-Chrome smoke test for the kanjia UI: log in, then click every nav tab
// and report which section is visible and how much content it rendered.
//
// No dependencies: Node 22+ ships fetch and WebSocket, which is all CDP needs.
const { spawn } = require("child_process");

const CHROME = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9317;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new",
    "--disable-gpu",
    "--no-first-run",
    "--no-default-browser-check",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + require("path").join(require("os").tmpdir(), "kj-chrome-profile"),
    "about:blank",
  ], { stdio: "ignore" });

  try {
    let version = null;
    for (let i = 0; i < 60; i++) {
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
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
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
    await sleep(1500);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return "login-failed:" + JSON.stringify(d);
    })()`);
    console.log("login:", boot);
    if (boot !== "token-ok") throw new Error("cannot log in through the UI");

    await evalJS(`location.reload()`);
    await sleep(3000);

    const navCount = await evalJS(`document.querySelectorAll("nav button").length`);
    console.log("nav buttons:", navCount);

    for (const tab of ["overview", "live", "playback", "events", "system"]) {
      const r = await evalJS(`(async () => {
        const b = [...document.querySelectorAll("nav button")].find((x) => x.dataset.tab === ${JSON.stringify(tab)});
        if (!b) return { tab: ${JSON.stringify(tab)}, error: "no button" };
        b.click();
        await new Promise((r) => setTimeout(r, 1200));
        const sec = document.getElementById("tab-" + ${JSON.stringify(tab)});
        const visible = sec && !sec.classList.contains("hide");
        const others = ["overview","live","playback","events","system"].filter((t) => t !== ${JSON.stringify(tab)})
          .filter((t) => { const e = document.getElementById("tab-" + t); return e && !e.classList.contains("hide"); });
        return { tab: ${JSON.stringify(tab)}, visible, alsoVisible: others, bytes: sec ? sec.innerHTML.length : 0,
                 active: (document.querySelector("nav button.on") || {}).textContent || "" };
      })()`);
      console.log(JSON.stringify(r));
    }
    ws.close();
  } finally {
    chrome.kill();
  }
}

main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
