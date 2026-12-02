// Playback E2E: open a segment through the deep link, verify decode, then
// exercise next-segment switching and the speed control.
const http = require("http");
const { spawn } = require("child_process");
const os = require("os");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9700 + Math.floor(Math.random() * 200);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function req(method, path, body, token) {
  return new Promise((res, rej) => {
    const u = new URL(path, BASE);
    const headers = { "Content-Type": "application/json" };
    if (token) headers.Authorization = "Bearer " + token;
    const r = http.request({ hostname: u.hostname, port: u.port, path: u.pathname + u.search, method, headers }, (resp) => {
      let d = ""; resp.on("data", (c) => (d += c)); resp.on("end", () => res({ status: resp.statusCode, body: d }));
    });
    r.on("error", rej); r.end(body ? JSON.stringify(body) : undefined);
  });
}

(async () => {
  const tok = JSON.parse((await req("POST", "/api/auth/login", { username: USER, password: PASS })).body).token;
  const cams = JSON.parse((await req("GET", "/api/cameras", null, tok)).body);
  const lens = cams.cameras[0].lenses[0].id;
  const from = Date.now() - 2 * 3600e3;
  const recs = JSON.parse((await req("GET", `/api/recordings?lens=${encodeURIComponent(lens)}&from=${from}&limit=50`, null, tok)).body);
  const list = (recs.segments || []).slice().sort((a, b) => a.start_ms - b.start_ms);
  if (!list.length) { console.log("no recordings for", lens); process.exit(1); }
  const first = list[0], second = list[1] || null;
  const day = new Date(first.start_ms).toISOString().slice(0, 10);
  console.log("lens:", lens, "segments:", list.length, "first:", new Date(first.start_ms).toISOString(), "dur:", ((first.end_ms - first.start_ms) / 1000).toFixed(1) + "s");

  const child = spawn(CHROME, ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-pb-" + Date.now(), "--no-first-run", "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
  let version = null;
  for (let i = 0; i < 40 && !version; i++) { try { version = JSON.parse((await req("GET", "/json/version")).body); } catch (_) { await sleep(250); } }
  const target = JSON.parse((await new Promise((res, rej) => {
    const r = http.request({ hostname: "127.0.0.1", port: PORT, path: "/json/new?" + encodeURIComponent(BASE + "/"), method: "PUT" }, (resp) => { let d = ""; resp.on("data", (c) => (d += c)); resp.on("end", () => res(d)); });
    r.on("error", rej); r.end();
  })));
  
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  let id = 0; const pend = new Map(); const errors = [];
  const send = (m, p) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (m) => { const d = JSON.parse(m.data); if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); } else if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text); };
  await send("Runtime.enable");
  await send("Page.enable");
  await sleep(1500);
  await send("Runtime.evaluate", { expression: `localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/playback?lens=${encodeURIComponent(lens)}&day=${day}&t=${first.start_ms + 3000}"; location.reload();` });
  await sleep(7000);
  const probe = `(() => { const v = [document.getElementById("pbA"), document.getElementById("pbB")].filter(Boolean); return JSON.stringify({ v: v.map(x => ({ src: (x.src || "").slice(-40), rs: x.readyState, t: +x.currentTime.toFixed(2), d: +((x.duration || 0).toFixed ? x.duration.toFixed(2) : 0), err: x.error ? x.error.code : 0, w: x.videoWidth })), clock: (document.getElementById("pbClock") || {}).textContent, rows: document.querySelectorAll("[data-pick]").length }); })()`;
  let out = JSON.parse((await send("Runtime.evaluate", { expression: probe, returnByValue: true })).result.value);
  console.log("play:", JSON.stringify(out));

  // switch to the next segment and re-check
  await send("Runtime.evaluate", { expression: `document.getElementById("pbNextSeg").click()` });
  await sleep(4000);
  out = JSON.parse((await send("Runtime.evaluate", { expression: probe, returnByValue: true })).result.value);
  console.log("after next-seg:", JSON.stringify(out));

  // 4x speed
  await send("Runtime.evaluate", { expression: `const s = document.getElementById("pbSpeed"); s.value = "4"; s.dispatchEvent(new Event("change"));` });
  await sleep(2500);
  out = JSON.parse((await send("Runtime.evaluate", { expression: `(() => { const v = [document.getElementById("pbA"), document.getElementById("pbB")].find(x => x && x.readyState > 0); return JSON.stringify({ rate: v ? v.playbackRate : null, t: v ? +v.currentTime.toFixed(2) : null }); })()`, returnByValue: true })).result.value);
  console.log("speed:", JSON.stringify(out));
  console.log("errors:", JSON.stringify(errors.slice(0, 4)));
  ws.close(); child.kill(); process.exit(0);
})();
