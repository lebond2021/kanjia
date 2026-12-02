// Verify the details added after the M8 pass:
//   1. playback list multi-select + bulk delete bar
//   2. overview banners (only when something is wrong — expect none here)
//   3. cameras page per-lens disk usage line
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
    "--user-data-dir=" + os.tmpdir() + "/kj-detail-" + Date.now(),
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
  await sleep(1800);
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)});`);

  // --- playback: tick two rows, read the bar, then clear -------------------
  await evl(`location.hash = "#/playback"; location.reload();`);
  await sleep(6000);
  const opened = await evl(`document.querySelector("#pbToggleList").click(), "opened"`);
  await sleep(800);
  const picks = await evl(`(() => {
    const rows = [...document.querySelectorAll("#pbList [data-pick]")];
    if (rows.length < 2) return { rows: rows.length };
    rows[0].click(); rows[1].click();
    const bar = document.querySelector("#pbSelBar");
    return {
      rows: rows.length,
      barShown: bar && !bar.classList.contains("hide"),
      info: document.querySelector("#pbSelInfo").textContent,
      selRows: document.querySelectorAll("#pbList tr.sel").length,
    };
  })()`);
  const cleared = await evl(`(() => {
    document.querySelector("#pbSelClear").click();
    const bar = document.querySelector("#pbSelBar");
    return { barHidden: bar.classList.contains("hide"), selRows: document.querySelectorAll("#pbList tr.sel").length };
  })()`);
  const allToggle = await evl(`(() => {
    const all = document.querySelector("#pbAll");
    if (!all) return { missing: true };
    all.click();
    const n = document.querySelectorAll("#pbList [data-pick]:checked").length;
    document.querySelector("#pbSelClear").click();
    return { selected: n };
  })()`);

  // --- overview: banners should be absent on a healthy box ----------------
  await evl(`location.hash = "#/overview"`);
  await sleep(3500);
  const ov = await evl(`({
    stats: document.querySelectorAll("#view .stat").length,
    banners: [...document.querySelectorAll("#view .banner")].map((b) => b.textContent.trim().slice(0, 40)),
  })`);

  // --- cameras: per-lens usage line ---------------------------------------
  await evl(`location.hash = "#/cameras"`);
  await sleep(4500);
  const cams = await evl(`({
    cards: document.querySelectorAll(".cam-card").length,
    lensCards: document.querySelectorAll(".lens-card").length,
    usageLines: [...document.querySelectorAll(".lens-card .faint")].map((n) => n.textContent.trim()),
  })`);

  console.log(JSON.stringify({ picks, cleared, allToggle, ov, cams, errors }, null, 2));
  ws.close(); child.kill();
  process.exit(0);
})().catch((e) => { console.error(e); process.exit(1); });
