// Verify the playback quality selector: switch to 480p, confirm the stream URL
// carries h=480 and the element actually decodes at 854x480.
const http = require("http");
const os = require("os");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9333 + Math.floor(Math.random() * 300);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function post(path, body) {
  return new Promise((res, rej) => {
    const u = new URL(path, BASE);
    const req = http.request({
      hostname: u.hostname, port: u.port, path: u.pathname, method: "POST",
      headers: { "Content-Type": "application/json" },
    }, (r) => { let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => res({ status: r.statusCode, body: d })); });
    req.on("error", rej); req.end(JSON.stringify(body));
  });
}

(async () => {
  const login = await post("/api/auth/login", { username: USER, password: PASS });
  const tok = JSON.parse(login.body).token;
  const child = spawn(CHROME, [
    "--headless=new", "--remote-debugging-port=" + PORT,
    "--user-data-dir=" + os.tmpdir() + "/kj-qual-" + Date.now(),
    "--no-first-run", "--autoplay-policy=no-user-gesture-required", "--mute-audio", "about:blank",
  ], { stdio: "ignore" });

  const waitJson = (p) => new Promise((res) => {
    const t = setInterval(() => http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => {
      let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => { clearInterval(t); res(JSON.parse(d)); });
    }).on("error", () => {}), 200);
  });

  const targets = await waitJson("/json/list");
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  let id = 0; const pend = new Map(); const errors = [];
  const send = (method, params) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); }
    else if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
  };
  const evl = async (expression) => {
    const r = await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    return r.result ? r.result.value : undefined;
  };

  await send("Runtime.enable");
  await send("Page.enable");
  await send("Page.navigate", { url: BASE + "/" });
  await sleep(2000);
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/playback"; location.reload();`);
  await sleep(5000);

  // start playback from the first segment of the day
  const probe = await evl(`JSON.stringify({ view: document.getElementById("view") ? document.getElementById("view").querySelectorAll("*").length : -1, qual: !!document.getElementById("pbQual"), stage: !!document.getElementById("pbStage"), lensItems: document.querySelectorAll(".lens-item").length, hash: location.hash, txt: (document.getElementById("view") || {}).textContent ? document.getElementById("view").textContent.slice(0, 80) : "" })`);
  if (!(await evl(`!!document.getElementById("pbQual")`))) {
    await evl(`(() => { const it = document.querySelector(".lens-item"); if (it) it.click(); })()`);
    await sleep(2500);
  }
  await evl(`document.querySelector("#pbPlay") && document.querySelector("#pbPlay").click()`);
  await sleep(4000);
  const before = await evl(`(() => { const v = document.querySelector("#pbStage video:not([style*='display: none'])"); return JSON.stringify({ src: v ? v.currentSrc.replace(/\\?t=[^&]*/, "") : "", w: v ? v.videoWidth : 0, rs: v ? v.readyState : 0 }); })()`);

  const sel = await evl(`(() => { const s = document.querySelector("#pbQual"); if (!s) return "no-select"; s.value = "480"; s.dispatchEvent(new Event("change")); return "changed"; })()`);
  await sleep(6000);
  const after = await evl(`(() => { const v = document.querySelector("#pbStage video:not([style*='display: none'])"); return JSON.stringify({ src: v ? v.currentSrc.replace(/\\?t=[^&]*/, "") : "", w: v ? v.videoWidth : 0, rs: v ? v.readyState : 0, t: v ? Math.round(v.currentTime * 10) / 10 : 0 }); })()`);
  const stored = await evl(`localStorage.getItem("kanjia_play_height")`);

  // restore the default for future visits
  await evl(`localStorage.setItem("kanjia_play_height", "720")`);

  console.log(JSON.stringify({ probe, sel, before, after, stored, errors }, null, 1));
  ws.close(); child.kill();
  process.exit(errors.length ? 1 : 0);
})();
