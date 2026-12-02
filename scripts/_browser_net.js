// Measure real download throughput from the browser's own fetch stack.
const { spawn } = require("child_process");
const http = require("http");
const os = require("os");

const BASE = "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9600 + Math.floor(Math.random() * 150);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function login() {
  return new Promise((res, rej) => {
    const body = JSON.stringify({ username: "admin", password: PASS });
    const r = http.request({ host: "192.168.50.20", port: 8600, path: "/api/auth/login", method: "POST", headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(body) } }, (resp) => {
      let d = ""; resp.on("data", (c) => (d += c)); resp.on("end", () => res(JSON.parse(d).token));
    });
    r.on("error", rej); r.end(body);
  });
}

(async () => {
  const tok = await login();
  const child = spawn(CHROME, ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-net-" + Date.now(), BASE + "/"], { stdio: "ignore" });
  const getJ = (p) => new Promise((res, rej) => http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => { let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => res(d)); }).on("error", rej));
  let t = null;
  for (let i = 0; i < 80 && !t; i++) { try { t = JSON.parse(await getJ("/json/list")).find((x) => x.type === "page"); } catch (_) { await sleep(250); } }
  const ws = new WebSocket(t.webSocketDebuggerUrl);
  let id = 0; const pend = new Map();
  const send = (m, p) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (m) => { const d = JSON.parse(m.data); if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); } };
  await send("Runtime.enable");
  await sleep(2500);
  const expr = `(async () => {
    const tok = ${JSON.stringify(tok)};
    const segs = await (await fetch("/api/recordings?limit=5", {headers:{Authorization:"Bearer "+tok}})).json();
    const seg = segs.segments[0];
    const url = "/media/" + seg.id + "?t=" + encodeURIComponent(tok) + "&codec=h264&h=720";
    const t0 = performance.now();
    const resp = await fetch(url, {headers:{Range:"bytes=0-2097151"}});
    const buf = await resp.arrayBuffer();
    const dt = (performance.now() - t0) / 1000;
    const t1 = performance.now();
    const r2 = await fetch("/api/system/info", {headers:{Authorization:"Bearer "+tok}});
    await r2.json();
    return JSON.stringify({status: resp.status, bytes: buf.byteLength, sec: +dt.toFixed(2), kbps: Math.round(buf.byteLength/dt/1024), info_ms: Math.round(performance.now()-t1)});
  })()`;
  const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
  console.log("browser fetch:", r.result.value || JSON.stringify(r));
  ws.close(); child.kill(); process.exit(0);
})();
