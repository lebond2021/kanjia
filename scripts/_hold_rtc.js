// Hold one WebRTC viewer for a while so the CPU cost of the transcoded path
// can be measured against a baseline. Prints one line per 5 seconds.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const HOLD = Number(process.env.HOLD_SEC || 75);
const LENS = process.env.LENS || "";
const PORT = 9369;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const chrome = spawn(CHROME, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    "--autoplay-policy=no-user-gesture-required", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-hold-rtc-" + Date.now()), "about:blank"], { stdio: "ignore" });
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
    await sleep(700);
    await js(`(async () => { const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) }); const d = await r.json(); localStorage.setItem("kanjia_token", d.token); return d.token; })()`);

    const lens = LENS || await js(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/cameras", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      const cam = (d.cameras || [])[0] || {};
      return ((cam.lenses || [])[0] || {}).id || "";
    })()`);
    if (!lens) throw new Error("no lens");
    console.log("lens " + lens);
    await js("window.__lens = " + JSON.stringify(lens) + "; 'ok'");
    const started = Date.now();
    const res = await js(`(async () => {
      const pc = new RTCPeerConnection({ iceServers: [] });
      window.__pc = pc;
      pc.addTransceiver("video", { direction: "recvonly" });
      const v = document.createElement("video");
      v.muted = true; v.autoplay = true; v.playsInline = true;
      v.style.width = "320px"; document.body.appendChild(v);
      pc.ontrack = (e) => { v.srcObject = e.streams[0]; v.play().catch(() => {}); };
      window.__video = v;
      await pc.setLocalDescription(await pc.createOffer());
      await new Promise((r) => { if (pc.iceGatheringState === "complete") return r(); pc.addEventListener("icegatheringstatechange", () => { if (pc.iceGatheringState === "complete") r(); }); setTimeout(r, 2500); });
      const r = await fetch("/api/webrtc/" + encodeURIComponent(window.__lens), { method: "POST", headers: { "Content-Type": "application/sdp", Authorization: "Bearer " + localStorage.getItem("kanjia_token") }, body: pc.localDescription.sdp });
      if (!r.ok) return "http " + r.status + " " + (await r.text()).slice(0, 120);
      await pc.setRemoteDescription({ type: "answer", sdp: await r.text() });
      return "ok";
    })()`);
    console.log("negotiation " + res + " in " + (Date.now() - started) + " ms");

    for (let i = 0; i < Math.ceil(HOLD / 5); i++) {
      await sleep(5000);
      const s = await js(`(() => ({ w: window.__video ? window.__video.videoWidth : 0, h: window.__video ? window.__video.videoHeight : 0,
        t: window.__video ? Number(window.__video.currentTime.toFixed(1)) : -1,
        st: window.__pc ? window.__pc.connectionState : "?" }))()`);
      const stats = await js(`(async () => {
        const st = await window.__pc.getStats();
        let frames = 0, bytes = 0, jitter = 0;
        st.forEach((r) => { if (r.type === "inbound-rtp" && r.kind === "video") { frames = r.framesDecoded || 0; bytes = r.bytesReceived || 0; jitter = r.jitter || 0; } });
        return { frames, bytes, jitter };
      })()`);
      console.log(`${new Date().toISOString().slice(11, 19)} ${s.w}x${s.h} t=${s.t} ${s.st} decoded=${stats.frames} bytes=${stats.bytes}`);
    }
    ws.close();
  } finally { chrome.kill(); }
})();
