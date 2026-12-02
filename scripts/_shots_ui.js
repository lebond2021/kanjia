// Screenshots of the redesigned UI at desktop and phone widths.
//   $env:KANJIA_PASS="..."; node scripts/_shots_ui.js
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");
const fs = require("fs");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.SHOT_DIR || "C:\\Users\\nick\\Documents\\micamera\\kanjia\\runs\\ui";
const PORT = 9336;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(OUT, { recursive: true });
  const chrome = spawn(CHROME, ["--headless=new", "--disable-gpu", "--hide-scrollbars", "--incognito",
    "--autoplay-policy=no-user-gesture-required",
    `--remote-debugging-port=${PORT}`, "--user-data-dir=" + path.join(os.tmpdir(), "kj-shots-" + Date.now()), "about:blank"], { stdio: "ignore" });
  try {
    let v = null;
    for (let i = 0; i < 80; i++) { try { v = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch { await sleep(250); } }
    const t = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(t.webSocketDebuggerUrl);
    await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
    let id = 0; const pend = new Map();
    ws.onmessage = (e) => { const m = JSON.parse(e.data); if (m.id && pend.has(m.id)) { const p = pend.get(m.id); pend.delete(m.id); m.error ? p.j(m.error) : p.r(m.result); } };
    const send = (method, params = {}) => new Promise((r, j) => { const n = ++id; pend.set(n, { r, j }); ws.send(JSON.stringify({ id: n, method, params })); });
    const ev = async (expr) => (await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true })).result.value;

    await send("Page.enable"); await send("Runtime.enable");
    await sleep(900);
    // Log in through the form like a user: injecting a token races the boot
    // request, whose 401 handler clears localStorage after the write.
    await ev(`location.href=${JSON.stringify(APP)}`);
    await sleep(1800);
    await ev(`(() => {
      document.getElementById("loginUser").value = "admin";
      document.getElementById("loginPass").value = ${JSON.stringify(PASS)};
      document.getElementById("loginBtn").click();
    })()`);
    for (let i = 0; i < 60; i++) {
      if (await ev(`!document.getElementById("app").classList.contains("hide")`)) break;
      await sleep(200);
    }
    await sleep(1200);

    const shot = async (name) => {
      const { data } = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
      const f = path.join(OUT, name + ".png");
      fs.writeFileSync(f, Buffer.from(data, "base64"));
      console.log("saved", f, fs.statSync(f).size);
    };

    for (const [w, tag] of [[1440, "desk"], [390, "phone"]]) {
      await send("Emulation.setDeviceMetricsOverride", { width: w, height: 900, deviceScaleFactor: w <= 390 ? 2 : 1, mobile: w <= 390 });
      if (w <= 390) await send("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 5 });
      // Reboot per width: swapping metrics mid-session leaves views half-relaid,
      // and a real phone always boots at its own width.
      await send("Page.reload");
      for (let i = 0; i < 40; i++) {
        if (await ev(`!!document.querySelector("#app:not(.hide) #view")`)) break;
        await sleep(150);
      }
      for (const r of ["overview", "live", "playback", "events", "cameras", "settings"]) {
        await ev(`location.hash="#/${r}"`);
        // Overview and events both wait on API calls; poll for real content so
        // the shot never captures a skeleton.
        for (let i = 0; i < 40; i++) {
          const done = await ev(`(() => {
            if (!document.querySelector("#view .page-head")) return false;
            if (location.hash.includes("events")) return !document.querySelector("#evGrid .skeleton");
            if (location.hash.includes("overview")) return !!document.querySelector("#view .stat");
            if (location.hash.includes("live")) {
              const vs = [...document.querySelectorAll("#view video")];
              return vs.length > 0 && vs.some((v) => v.readyState >= 2);
            }
            if (location.hash.includes("playback")) {
              const vs = [...document.querySelectorAll("#pbStage video")];
              return vs.some((v) => v.readyState >= 2 && v.videoWidth > 0);
            }
            return true;
          })()`);
          if (done) break;
          await sleep(200);
        }
        await sleep(900);
        await shot(`${tag}-${r}`);
      }
    }
  } finally { chrome.kill(); }
}
main().catch((e) => { console.error(e); process.exit(1); });
