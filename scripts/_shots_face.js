// Screenshot: 人脸录入选择器（从已检测到的人脸里挑一张）。
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = path.resolve(__dirname, "..", "runs", "face");
const PORT = 9342;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(OUT, { recursive: true });
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-face-" + Date.now()),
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
    const until = async (expr, tries = 80) => {
      for (let i = 0; i < tries; i++) {
        try {
          const v = await evalJS(expr);
          if (v) return v;
        } catch (_) {
          // Context is destroyed while the page navigates; retry.
        }
        await sleep(250);
      }
      return null;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(1600);

    const login = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      localStorage.setItem("kanjia_token", d.token || "");
      return r.status;
    })()`);
    console.log("login", login);
    await send("Page.navigate", { url: APP });
    await sleep(2200);

    await send("Page.navigate", { url: APP + "#/settings?sec=face" });
    await sleep(2400);
    // Log in through the form (it always exists, hidden when a session is live):
    // dispatching submit works whether or not the card is visible.
    await evalJS(`(() => {
      document.getElementById("loginUser").value = "admin";
      document.getElementById("loginPass").value = ${JSON.stringify(PASS)};
      document.getElementById("loginForm").dispatchEvent(new Event("submit", { cancelable: true, bubbles: true }));
      return "submit";
    })()`);
    let ready = await until(`document.getElementById("pAdd") ? 1 : 0`, 80);
    if (!ready) throw new Error("face section did not render");
    await evalJS(`window.scrollTo(0, 0); "top"`);
    await sleep(400);
    await shot("settings-face.png");

    await evalJS(`(() => {
      const b = document.querySelector("[data-face-add]");
      if (b) b.click();
      return b ? "open" : "none";
    })()`);
    // The picker lives behind a person row; make sure there is one.
    let scanReady = await until(`document.getElementById("fpScan") ? 1 : 0`, 12);
    if (!scanReady) {
      await evalJS(`(async () => {
        await fetch("/api/persons", { method: "POST",
          headers: { "Content-Type": "application/json", Authorization: "Bearer " + localStorage.getItem("kanjia_token") },
          body: JSON.stringify({ name: "示例人物" }) });
        return "made";
      })()`);
      await send("Page.reload");
      await sleep(2400);
      await until(`document.querySelector("[data-face-add]") ? 1 : 0`, 60);
      await evalJS(`document.querySelector("[data-face-add]").click(); "open"`);
      scanReady = await until(`document.getElementById("fpScan") ? 1 : 0`);
    }
    await evalJS(`document.getElementById("fpScan").click(); "scan"`);
    const tiles = await until(`document.querySelectorAll("#fpGrid .face-item").length || null`, 120);
    console.log("candidates", tiles);
    if (tiles) {
      await evalJS(`document.querySelector("#fpGrid .face-item").click(); "pick"`);
    }
    await sleep(500);
    await shot("picker.png");

    // Leave the library as we found it: the demo person exists only for the shot.
    await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/persons", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      for (const p of d.persons || []) {
        if (p.name === "示例人物" && !p.face_count) {
          await fetch("/api/persons/" + p.id, { method: "DELETE", headers: { Authorization: "Bearer " + t } });
        }
      }
      return "cleaned";
    })()`);
  } finally {
    try { ws && ws.close(); } catch {}
    chrome.kill();
  }
}

main().then(() => process.exit(0)).catch((e) => { console.error(e); process.exit(1); });
