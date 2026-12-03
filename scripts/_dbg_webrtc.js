// Debug: run one WebRTC negotiation inside the page and print what the server said.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9368;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const chrome = spawn(CHROME, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    "--autoplay-policy=no-user-gesture-required", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-dbg-rtc-" + Date.now()), "about:blank"], { stdio: "ignore" });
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
      if (out.exceptionDetails) return { error: out.exceptionDetails.text + " " + JSON.stringify(out.exceptionDetails.exception || out.exceptionDetails) };
      return out.result && out.result.value;
    };
    await send("Runtime.enable");
    await sleep(800);
    await js(`(async () => { const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) }); const d = await r.json(); localStorage.setItem("kanjia_token", d.token); return "ok"; })()`);

    const out = await js(`(async () => {
      const info = {};
      const lens = "4f83d53103567a43#1";
      const pc = new RTCPeerConnection({ iceServers: [] });
      pc.addTransceiver("video", { direction: "recvonly" });
      await pc.setLocalDescription(await pc.createOffer());
      await new Promise((res) => { if (pc.iceGatheringState === "complete") return res(); pc.addEventListener("icegatheringstatechange", () => { if (pc.iceGatheringState === "complete") res(); }); setTimeout(res, 2500); });
      info.sdpHead = (pc.localDescription.sdp || "").slice(0, 40);
      info.sdpLen = (pc.localDescription.sdp || "").length;
      info.offer = pc.localDescription.sdp;
      const r = await fetch("/api/webrtc/" + encodeURIComponent(lens), { method: "POST", headers: { "Content-Type": "application/sdp", Authorization: "Bearer " + localStorage.getItem("kanjia_token") }, body: pc.localDescription.sdp });
      info.status = r.status;
      const text = await r.text();
      info.body = text.slice(0, 300);
      if (r.ok) {
        await pc.setRemoteDescription({ type: "answer", sdp: text });
        info.remoteSet = true;
        await new Promise((res) => setTimeout(res, 4000));
        info.conn = pc.connectionState;
        info.ice = pc.iceConnectionState;
      }
      pc.close();
      return info;
    })()`);
    console.log(JSON.stringify(out, null, 2));
    if (out && out.offer) {
      require("fs").writeFileSync(path.join(__dirname, "..", "runs", "chrome-offer.sdp"), out.offer);
      console.log("saved runs/chrome-offer.sdp");
    }
    ws.close();
  } finally { chrome.kill(); }
})();
