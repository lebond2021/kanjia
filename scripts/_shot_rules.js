// Screenshot the region-rules card for the delivery note.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9360;
const OUT = process.env.OUT || path.join(__dirname, "..", "runs", "rules", "settings-rules.png");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const chrome = spawn(CHROME, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    `--remote-debugging-port=${PORT}`, "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-rules-" + Date.now()),
    "--window-size=1440,1400", "about:blank"], { stdio: "ignore" });
  let ws;
  try {
    let v = null;
    for (let i = 0; i < 80; i++) { try { v = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch (_) { await sleep(250); } }
    if (!v) throw new Error("no CDP");
    const t = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(t.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pend = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pend.has(m.id)) { const { res, rej } = pend.get(m.id); pend.delete(m.id); m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result); }
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const n = ++id; pend.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })); });
    const js = async (e) => { const o = await send("Runtime.evaluate", { expression: e, awaitPromise: true, returnByValue: true }); return o.result && o.result.value; };
    await send("Page.enable"); await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1425, height: 1500, deviceScaleFactor: 1, mobile: false });
    await sleep(600);
    await js(`(async () => { const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) }); const d = await r.json(); if (d.token) localStorage.setItem("kanjia_token", d.token); return "ok"; })()`);
    await js(`location.hash = "#/settings"; location.reload(); "go"`);
    await sleep(3000);
    await js(`document.querySelector('#setNav [data-sec="motion"]').click(); "clicked"`);
    await sleep(2000);
    // Draw one interest area and one line so the screenshot shows a populated table,
    // then undo both so nothing is persisted.
    await js(`(() => {
      const cv = document.getElementById("rCanvas");
      const r = cv.getBoundingClientRect();
      const at = (fx, fy) => ({ clientX: r.left + fx * r.width, clientY: r.top + fy * r.height });
      const fire = (t, p) => cv.dispatchEvent(new PointerEvent(t, { ...p, bubbles: true, pointerId: 1, isPrimary: true }));
      fire("pointerdown", at(0.22, 0.30)); fire("pointermove", at(0.62, 0.66)); fire("pointerup", at(0.62, 0.66));
      document.getElementById("rModeLine").click();
      fire("pointerdown", at(0.08, 0.82)); fire("pointerup", at(0.08, 0.82));
      fire("pointerdown", at(0.92, 0.82)); fire("pointerup", at(0.92, 0.82));
      document.getElementById("rStage").scrollIntoView({ block: "center" });
      return document.querySelectorAll("#rBody [data-rdel]").length;
    })()`);
    await sleep(800);
    const shot = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    fs.writeFileSync(OUT, Buffer.from(shot.data, "base64"));
    console.log("saved", OUT, fs.statSync(OUT).size, "bytes");
    // Leave the editor clean again.
    await js(`(() => { document.getElementById("rUndo").click(); document.getElementById("rUndo").click(); return document.querySelectorAll("#rBody [data-rdel]").length; })()`);
  } finally { if (ws) try { ws.close(); } catch (_) {} chrome.kill(); }
})().catch((e) => { console.error("err", e.message); process.exitCode = 1; });
