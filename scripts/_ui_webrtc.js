// UI check: the WebRTC "low latency" button on the live wall.
//
// Assertions stay ASCII; playback is judged by videoWidth (a decoded frame)
// rather than by pixel colours, because a canvas read on a live video element
// is not reliable across browsers.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9367;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const checks = [];
const check = (name, ok, extra = "") => {
  checks.push({ name, ok: !!ok });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${extra ? " - " + extra : ""}`);
};

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    "--autoplay-policy=no-user-gesture-required",
    "--use-fake-ui-for-media-stream",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-rtc-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("no CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const errors = [];
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) {
        const { res, rej } = pending.get(m.id);
        pending.delete(m.id);
        m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result);
        return;
      }
      if (m.method === "Runtime.exceptionThrown") {
        errors.push((m.params.exceptionDetails || {}).text || "exception");
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params }));
    });
    const evalJS = async (expression, userGesture = false) => {
      const out = await send("Runtime.evaluate", {
        expression,
        awaitPromise: true,
        returnByValue: true,
        userGesture,
      });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text + " " + JSON.stringify(out.exceptionDetails.exception || {}));
      return out.result && out.result.value;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(800);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/live"; location.reload(); "go"`);
    await sleep(5000);

    const tiles = await evalJS(`document.querySelectorAll(".tile").length`);
    check("live wall renders tiles", tiles >= 1, `tiles=${tiles}`);
    const rtcButtons = await evalJS(`document.querySelectorAll('.tile [data-act="rtc"]').length`);
    check("every tile offers low latency", rtcButtons === tiles, `buttons=${rtcButtons}`);

    const lensID = await evalJS(`document.querySelector(".tile").dataset.lens`);
    check("tile carries a lens id", !!lensID, lensID);

    await evalJS(`document.querySelector('.tile [data-act="rtc"]').click(); "clicked"`);

    let connected = false;
    let width = 0;
    for (let i = 0; i < 40; i++) {
      await sleep(1000);
      const st = await evalJS(`(() => {
        const t = document.querySelector(".tile");
        const v = t.querySelector("video");
        const b = t.querySelector('[data-role="state"]');
        return { w: v.videoWidth, hasStream: !!v.srcObject, cls: b.className, text: b.textContent };
      })()`);
      width = st.w;
      if (width > 0) { connected = true; break; }
    }
    check("video decodes frames over WebRTC", connected, `videoWidth=${width}`);

    const hasStream = await evalJS(`!!document.querySelector('.tile video').srcObject`);
    check("element plays a MediaStream", hasStream);

    // Sound: the server sends a second Opus track. webkitAudioDecodedByteCount
    // is not maintained for MediaStream playback, so ask WebRTC itself: an
    // inbound-rtp entry with samples means Opus really arrived and decoded.
    const readAudio = async () => evalJS(`(async () => {
      const v = document.querySelector(".tile video");
      const s = v.srcObject;
      const pc = window.__kanjiaRTC;
      let packets = 0, samples = 0, bytes = 0;
      if (pc) {
        const stats = await pc.getStats();
        stats.forEach((r) => {
          if (r.type === "inbound-rtp" && r.kind === "audio") {
            packets = r.packetsReceived || 0;
            samples = r.totalSamplesReceived || 0;
            bytes = r.bytesReceived || 0;
          }
        });
      }
      return { tracks: s ? s.getAudioTracks().length : 0, packets, samples, bytes, muted: v.muted };
    })()`, true);
    let audioTracks = 0;
    let audioBytesMuted = 0;
    let audioSamples = 0;
    let audioPackets = 0;
    for (let i = 0; i < 10; i++) {
      const st = await readAudio();
      audioTracks = st.tracks;
      audioBytesMuted = st.bytes;
      audioSamples = st.samples;
      audioPackets = st.packets;
      if (st.samples > 0) break;
      await sleep(1000);
    }
    await evalJS(`document.querySelector(".tile video").muted = false; "on"`);
    for (let i = 0; i < 10; i++) {
      const st = await readAudio();
      audioTracks = st.tracks;
      audioSamples = st.samples;
      audioPackets = st.packets;
      if (st.samples > 0) break;
      await sleep(1000);
    }
    check("an audio track is negotiated", audioTracks === 1, `tracks=${audioTracks}`);
    check(
      "audio arrives over WebRTC",
      audioSamples > 0,
      `packets=${audioPackets} samples=${audioSamples} bytes=${audioBytesMuted}`,
    );
    const badge = await evalJS(`document.querySelector('.tile [data-role="state"]').className`);
    check("state badge marks the tile live", /badge ok/.test(badge), badge);

    const viewers = await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/webrtc/viewers", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      return d.viewers || {};
    })()`);
    const n = Object.values(viewers || {}).reduce((a, b) => a + b, 0);
    check("server counts the viewer", n >= 1, JSON.stringify(viewers));

    // Switching away must close the peer connection instead of leaking it.
    await evalJS(`document.querySelector('.tile [data-act="solo"]')?.click(); "solo"`);
    await sleep(3000);
    const after = await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/webrtc/viewers", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      return Object.values(d.viewers || {}).reduce((a, b) => a + b, 0);
    })()`);
    check("re-mounting the wall closes the session", after === 0, `viewers=${after}`);

    check("no page errors", errors.length === 0, errors.join(" | ").slice(0, 200));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }

  const failed = checks.filter((c) => !c.ok).length;
  console.log(`\n${checks.length - failed}/${checks.length} checks passed`);
  process.exit(failed ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
