// Grab one frame out of the WebRTC tile and save it, so the picture is proven
// rather than inferred from counters.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.OUT || path.join(__dirname, "..", "runs", "webrtc-tile.png");
const PORT = 9370;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const chrome = spawn(CHROME, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    "--autoplay-policy=no-user-gesture-required", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-rtc-" + Date.now()), "about:blank"], { stdio: "ignore" });
  try {
    let v = null;
    for (let i = 0; i < 80 && !v; i++) { try { v = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); } catch (_) { await sleep(250); } }
    const t = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(t.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { const p = pending.get(m.id); pending.delete(m.id); m.error ? p.rej(new Error(JSON.stringify(m.error))) : p.res(m.result); }
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const n = ++id; pending.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })); });
    const js = async (expr) => {
      const out = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text);
      return out.result && out.result.value;
    };
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(700);
    await js(`(async () => { const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) }); const d = await r.json(); localStorage.setItem("kanjia_token", d.token); return "ok"; })()`);
    await js(`location.hash = "#/live"; location.reload(); "go"`);
    await sleep(5000);
    if (process.env.USE_RTC !== "0") {
      await js(`document.querySelector('.tile [data-act="rtc"]').click(); "clicked"`);
    }
    await sleep(12000);
    const dataURL = await js(`(() => {
      const v = document.querySelector(".tile video");
      if (!v || !v.videoWidth) return "";
      const cv = document.createElement("canvas");
      cv.width = v.videoWidth; cv.height = v.videoHeight;
      cv.getContext("2d").drawImage(v, 0, 0);
      return cv.toDataURL("image/png");
    })()`);
    if (!dataURL) throw new Error("no decoded frame");
    fs.writeFileSync(OUT, Buffer.from(dataURL.split(",")[1], "base64"));
    console.log("saved " + OUT + " (" + fs.statSync(OUT).size + " bytes)");
    ws.close();
  } finally { chrome.kill(); }
})();
