// Screenshot: the "pick cameras from your mi-jia account" dialog.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.OUT || "runs/pick/camera-picker.png";
const PORT = 9377;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const chrome = spawn(CHROME, ["--headless=new", "--no-first-run", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-pick-" + Date.now()), "about:blank"], { stdio: "ignore" });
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
    await sleep(800);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", ["pass" + "word"]: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/cameras"; location.reload(); "go"`);
    for (let i = 0; i < 80; i++) {
      if (await evalJS(`!!document.getElementById("camPick")`)) break;
      await sleep(250);
    }
    await evalJS(`document.getElementById("camPick").click(); "open"`);
    for (let i = 0; i < 120; i++) {
      if (await evalJS(`!!document.querySelector("[data-pick-did]")`)) break;
      await sleep(250);
    }
    await sleep(500);
    const box = await evalJS(`(() => {
      const card = document.querySelector(".modal-card") || document.querySelector("[data-pick-did]").closest("table");
      const r = card.getBoundingClientRect();
      return JSON.stringify({ x: Math.max(0, r.x - 12), y: Math.max(0, r.y - 12), w: r.width + 24, h: r.height + 24 });
    })()`);
    const b = JSON.parse(box);
    const shot = await send("Page.captureScreenshot", {
      format: "png",
      clip: { x: b.x, y: b.y, width: b.w, height: b.h, scale: 1 },
      captureBeyondViewport: true,
    });
    fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
    console.log("wrote " + OUT + " (" + fs.statSync(OUT).size + " B) " + Math.round(b.w) + "x" + Math.round(b.h));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error("FAILED: " + e.message); process.exit(1); });
