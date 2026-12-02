// Debug the standalone share viewer: what does the <video> actually do?
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const URL = process.argv[2];
const PORT = 9337;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--autoplay-policy=no-user-gesture-required",
    "--incognito", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-share-dbg-" + Date.now()), "about:blank",
  ], { stdio: "ignore" });
  try {
    let version;
    for (let i = 0; i < 60; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch { await sleep(250); }
    }
    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(URL)}`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0;
    const pending = new Map();
    const logs = [];
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { const p = pending.get(m.id); pending.delete(m.id); m.error ? p.rej(new Error(JSON.stringify(m.error))) : p.res(m.result); return; }
      if (m.method === "Runtime.exceptionThrown") logs.push("EXC " + JSON.stringify(m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text));
      if (m.method === "Runtime.consoleAPICalled") logs.push("LOG " + m.params.args.map((a) => a.value || a.description || a.type).join(" "));
      if (m.method === "Network.loadingFailed") logs.push("NET " + m.params.errorText + " " + m.params.type);
      if (m.method === "Network.responseReceived" && /\/api\/share\//.test(m.params.response.url)) logs.push("HTTP " + m.params.response.status + " " + m.params.response.url);
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const n = ++id; pending.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })); });
    const evalJS = async (expr) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      return r.exceptionDetails ? { err: r.exceptionDetails.text } : r.result.value;
    };
    await send("Runtime.enable"); await send("Network.enable"); await send("Page.enable");
    await sleep(12000);
    console.log("mime:", await evalJS(`(() => ({
      mse: typeof MediaSource,
      high: MediaSource.isTypeSupported('video/mp4; codecs="avc1.640032"'),
      main: MediaSource.isTypeSupported('video/mp4; codecs="avc1.4D4032"'),
    }))()`));
    console.log("state:", await evalJS(`(() => {
      const v = document.querySelector("#shGrid video");
      if (!v) return { tile: !!document.querySelector("#shGrid .share-tile"), html: document.getElementById("shGrid").innerText.slice(0,200) };
      return {
        rs: v.readyState, ns: v.networkState, err: v.error && v.error.code, w: v.videoWidth, h: v.videoHeight,
        t: v.currentTime, paused: v.paused, muted: v.muted,
        src: (v.currentSrc || v.src || "").slice(0, 90),
        state: (v.parentElement.querySelector(".sh-state") || {}).textContent,
        buffered: v.buffered.length ? [v.buffered.start(0), v.buffered.end(0)] : null,
      };
    })()`));
    console.log("logs:\n" + logs.slice(-20).join("\n"));
  } finally {
    chrome.kill();
  }
})();
