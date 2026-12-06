// Screenshots for v0.23.0: the background-stream pill, the live monitor wall,
// and the share board in carousel mode.
//   KANJIA_PASS=... node scripts/_shot_streams.js
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9392);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const SHARE = process.env.SHARE_URL || fs.readFileSync("runs/share_token.txt", "utf8").trim();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync("runs/live", { recursive: true });
  fs.mkdirSync("runs/share", { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-" + Date.now()),
    "--no-first-run", "--window-size=1440,1000",
    "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
  try {
    await sleep(2500);
    const list = await (await fetch(`${CDP}/json/list`)).json();
    const page = list.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    const ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
    };
    const send = (method, params = {}) => new Promise((res) => {
      const mid = ++id; pending.set(mid, res); ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJs = async (expr, userGesture = false) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true, userGesture });
      return r.result?.result?.value;
    };
    const shot = async (file) => {
      const png = await send("Page.captureScreenshot", { format: "png" });
      fs.writeFileSync(file, Buffer.from(png.result.data, "base64"));
      console.log("saved", file, fs.statSync(file).size);
    };
    await send("Page.enable"); await send("Runtime.enable");

    await send("Page.navigate", { url: `${BASE}/` });
    await sleep(2000);
    for (let i = 0; i < 5; i++) {
      await evalJs(`(() => { const u=document.querySelector("#loginUser"),p=document.querySelector("#loginPass");
        if(!u||!p) return false; u.value="admin"; p.value=${JSON.stringify(PASS)};
        document.querySelector("#loginForm").dispatchEvent(new Event("submit",{cancelable:true,bubbles:true})); return true; })()`);
      await sleep(1500);
      if (await evalJs(`localStorage.getItem("kanjia_token")||""`)) break;
    }

    // 1) Live wall playing, then walk away: the pill is the evidence.
    await evalJs(`location.hash = "#/live"`);
    for (let i = 0; i < 30; i++) {
      await sleep(600);
      if (await evalJs(`(() => { const v=document.querySelector("#lvGrid .tile video"); return !!(v && v.readyState>=2 && v.currentTime>0); })()`)) break;
    }
    await shot("runs/live/wall.png");
    await evalJs(`location.hash = "#/overview"`);
    await sleep(2200);
    await shot("runs/live/keepalive.png");

    // 2) Monitor mode, 2x2.
    await evalJs(`location.hash = "#/live"`);
    await sleep(1200);
    await evalJs(`document.querySelector("#lvMonitor").click()`, true);
    await sleep(2200);
    await shot("runs/live/monitor.png");
    await send("Input.dispatchKeyEvent", { type: "keyDown", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
    await send("Input.dispatchKeyEvent", { type: "keyUp", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
    await sleep(800);

    // 3) Share board in carousel mode.
    await send("Page.navigate", { url: SHARE + (SHARE.includes("?") ? "&" : "?") + "mode=carousel&sec=12" });
    for (let i = 0; i < 25; i++) {
      await sleep(700);
      if (await evalJs(`!!(window.__share && window.__share.tiles)`)) break;
    }
    await sleep(9000);
    await shot("runs/share/carousel.png");
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
