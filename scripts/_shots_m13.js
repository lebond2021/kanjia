// Screenshots for M13: settings → 人脸识别, playback → 检测索引, cameras → 检测开关.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = path.resolve(__dirname, "..", "runs", "m13");
const PORT = 9341;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(OUT, { recursive: true });
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m13s-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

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
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text);
      return out.result.value;
    };
    const shot = async (name) => {
      const { data } = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
      fs.writeFileSync(path.join(OUT, name), Buffer.from(data, "base64"));
      console.log("shot", name, fs.statSync(path.join(OUT, name)).size);
    };
    const go = async (hash, wait = 2200) => {
      await evalJS(`location.hash = ${JSON.stringify(hash)}`);
      await sleep(wait);
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(1800);

    const login = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      localStorage.setItem("kanjia_token", d.token || "");
      return r.status;
    })()`);
    console.log("login", login);
    await send("Page.navigate", { url: APP });
    await sleep(2500);

    // settings → 人脸识别
    await go("#/settings?sec=face", 2600);
    await shot("settings-face.png");

    // cameras → 每相机检测开关
    await go("#/cameras", 2600);
    await shot("cameras-detect.png");

    // playback → 检测索引
    await go("#/playback", 4200);
    const pane = await evalJS(`(async () => {
      const tab = [...document.querySelectorAll("#pbTabs button")].find(b => b.textContent.includes("检测索引"));
      if (tab) tab.click();
      await new Promise(r => setTimeout(r, 2600));
      return { tab: !!tab, items: document.querySelectorAll("#pbDetList .det-item").length,
               painted: (() => { const c = document.querySelector("#pbDetStrip"); if (!c) return 0;
                 const d = c.getContext("2d").getImageData(0, 0, c.width, c.height).data;
                 let n = 0; for (let i = 3; i < d.length; i += 4) if (d[i]) n++; return n; })() };
    })()`);
    console.log("detection pane", pane);
    await shot("playback-detections.png");
  } finally {
    try { ws && ws.close(); } catch {}
    chrome.kill();
  }
}

main().then(() => process.exit(0)).catch((e) => { console.error(e); process.exit(1); });
