// Screenshots of the M10 dashboard + settings sections (desktop 1440x900).
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.SHOT_DIR || path.join(process.cwd(), "runs", "m10");
const PORT = 9341;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(OUT, { recursive: true });
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--hide-scrollbars", "--incognito", `--remote-debugging-port=${PORT}`,
    "--window-size=1440,900",
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-" + Date.now()), "about:blank",
  ], { stdio: "ignore" });
  try {
    let v = null;
    for (let i = 0; i < 80; i++) {
      try { v = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch (_) { await sleep(250); }
    }
    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0;
    const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { const p = pending.get(m.id); pending.delete(m.id); m.error ? p.rej(new Error(JSON.stringify(m.error))) : p.res(m.result); }
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const n = ++id; pending.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })); });
    const evalJS = async (expression) => {
      const out = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text);
      return out.result.value;
    };
    await send("Page.enable"); await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(1200);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      localStorage.setItem("kanjia_token", d.token);
    })()`);
    await evalJS(`location.href = ${JSON.stringify(APP)}`);
    await sleep(2000);

    const shot = async (name) => {
      const { data } = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
      const file = path.join(OUT, name + ".png");
      fs.writeFileSync(file, Buffer.from(data, "base64"));
      console.log("saved", file, fs.statSync(file).size);
    };

    await evalJS(`location.hash = "#/overview"`); await sleep(2800); await shot("overview");
    await evalJS(`location.hash = "#/settings"`); await sleep(2200); await shot("settings-rec");
    for (const sec of ["motion", "ai", "stream"]) {
      await evalJS(`document.querySelector('#setNav a[data-sec="${sec}"]').click()`);
      await sleep(1600);
      await shot("settings-" + sec);
    }
    // AI self-test result panel
    await evalJS(`document.querySelector('#setNav a[data-sec="ai"]').click()`); await sleep(1200);
    await evalJS(`document.getElementById("aTest").click()`); await sleep(2500);
    await shot("settings-ai-test");
    await evalJS(`location.hash = "#/cameras"`); await sleep(2200); await shot("cameras");
    ws.close();
  } finally { chrome.kill(); }
}
main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
