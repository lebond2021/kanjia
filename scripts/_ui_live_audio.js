// Does the live page decode an audio track from the MSE stream?
//   KANJIA_PASS=... node scripts/_ui_live_audio.js
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9392);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? "  - " + detail : ""}`);
}

async function main() {
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-live-audio-" + Date.now()),
    "--no-first-run", "--autoplay-policy=no-user-gesture-required",
    "--window-size=1440,1000", "about:blank"], { stdio: "ignore" });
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
    const evalJs = async (expr) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.result && r.result.exceptionDetails) {
        throw new Error(r.result.exceptionDetails.text + " " + JSON.stringify(r.result.exceptionDetails.exception));
      }
      return r.result?.result?.value;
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
    await evalJs(`location.hash = "#/live"`);
    let stats = null;
    for (let i = 0; i < 15; i++) {
      await sleep(2000);
      stats = await evalJs(`(() => { const vs=[...document.querySelectorAll("#lvGrid video")];
        if (!vs.length) return null;
        const v = vs.sort((a,b)=>((b.webkitVideoDecodedByteCount||0)-(a.webkitVideoDecodedByteCount||0)))[0];
        return { ready: v.readyState, audioBytes: v.webkitAudioDecodedByteCount||0,
                 videoBytes: v.webkitVideoDecodedByteCount||0, t: v.currentTime, muted: v.muted }; })()`);
      if (stats && stats.ready >= 2 && stats.t > 0.5 && stats.audioBytes > 0) break;
    }
    console.log("stats", JSON.stringify(stats));
    check("video is playing", !!stats && stats.ready >= 2 && stats.t > 0.5, JSON.stringify(stats));
    check("audio track is decoded", !!stats && stats.audioBytes > 0,
      `audioBytes=${stats && stats.audioBytes}`);

    // unmute and confirm the elements really open up
    const before = stats ? stats.audioBytes : 0;
    await evalJs(`(() => { const b=document.querySelector("#lvMute"); if (b) b.click(); return !!b; })()`);
    await sleep(3000);
    const after = await evalJs(`(() => { const vs=[...document.querySelectorAll("#lvGrid video")];
      const v = vs.sort((a,b)=>((b.webkitVideoDecodedByteCount||0)-(a.webkitVideoDecodedByteCount||0)))[0] || {};
      const b = document.querySelector("#lvMute");
      return { muted: v.muted, audioBytes: v.webkitAudioDecodedByteCount||0,
               label: b ? b.textContent.trim() : "",
               stored: localStorage.getItem("kanjia_live_muted") }; })()`);
    check("the mute button turns sound on", after && after.muted === false && after.stored === "0",
      JSON.stringify(after));
    check("audio keeps decoding while unmuted", after && after.audioBytes > before,
      `${before} -> ${after && after.audioBytes}`);
    const shot = await send("Page.captureScreenshot", { format: "png" });
    require("node:fs").writeFileSync("runs/audio/live-sound.png", Buffer.from(shot.result.data, "base64"));
    console.log("shot runs/audio/live-sound.png");
  } finally {
    child.kill();
  }
  const bad = results.filter((r) => !r.ok).length;
  console.log(`\n${results.length - bad}/${results.length} passed`);
  process.exit(bad ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(2); });
