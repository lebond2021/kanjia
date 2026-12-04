// Screenshot: the live wall with a camera that sits on another network.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.OUT || "runs/away/live-away.png";
const PORT = 9379;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const chrome = spawn(CHROME, ["--headless=new", "--no-first-run", "--incognito",
    "--autoplay-policy=no-user-gesture-required",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-away-" + Date.now()), "about:blank"], { stdio: "ignore" });
  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("no CDP");
    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
    };
    const send = (method, params = {}) => new Promise((res) => {
      const mid = ++id; pending.set(mid, res);
      ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJS = async (expr) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.result?.exceptionDetails) throw new Error(r.result.exceptionDetails.text);
      return r.result?.result?.value;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });

    let logged = false;
    for (let i = 0; i < 10 && !logged; i++) {
      await evalJS(`(() => {
        const u = document.querySelector('#loginUser'), p = document.querySelector('#loginPass');
        if (!u || !p) return false;
        u.value = 'admin'; p.value = ${JSON.stringify(PASS)};
        document.querySelector('#loginForm').dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
        return true;
      })()`).catch(() => false);
      await sleep(1200);
      logged = await evalJS("!!localStorage.getItem('kanjia_token')").catch(() => false);
    }
    if (!logged) throw new Error("login failed");

    for (let i = 0; i < 12; i++) {
      await evalJS("document.querySelector('[data-tab=overview]').click(); true").catch(() => {});
      await sleep(400);
      await evalJS("document.querySelector('[data-tab=live]').click(); true").catch(() => {});
      await sleep(1500);
      const tiles = await evalJS("document.querySelectorAll('.tile').length").catch(() => 0);
      if (tiles > 0) break;
    }
    // Let the local streams paint before the shot.
    await sleep(9000);
    const shot = await send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
    console.log("saved", OUT, fs.statSync(OUT).size, "bytes");
  } finally {
    try { ws?.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error("error:", e.message); process.exit(2); });
