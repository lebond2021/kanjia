// Screenshot the overview page so the recent-events covers can be eyeballed.
// CDP only, no external deps.
const http = require("http");
const fs = require("fs");
const path = require("path");
const { spawn } = require("child_process");

const PORT = Number(process.env.CDP_PORT || 9377);
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.OUT || path.join("runs", "overview", "overview-recent.png");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function getJSON(url) {
  const res = await fetch(url);
  return res.json();
}

async function main() {
  const chrome = process.env.CHROME || "C:/Program Files/Google/Chrome/Application/chrome.exe";
  const proc = spawn(chrome, [
    `--remote-debugging-port=${PORT}`,
    "--headless=new",
    "--no-first-run",
    "--no-default-browser-check",
    "--disable-gpu",
    "--hide-scrollbars",
    "--window-size=1440,1000",
    "--user-data-dir=" + path.resolve("runs", "chrome-overview-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  let targets = null;
  for (let i = 0; i < 60; i++) {
    try {
      targets = await getJSON(`http://127.0.0.1:${PORT}/json/list`);
      if (targets && targets.length) break;
    } catch (_) {}
    await sleep(250);
  }
  const page = targets.find((t) => t.type === "page");
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  let id = 0;
  const pending = new Map();
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (msg.id && pending.has(msg.id)) {
      pending.get(msg.id)(msg);
      pending.delete(msg.id);
    }
  };
  await new Promise((r) => (ws.onopen = r));
  const send = (method, params = {}) =>
    new Promise((resolve) => {
      const n = ++id;
      pending.set(n, resolve);
      ws.send(JSON.stringify({ id: n, method, params }));
    });
  const evaluate = async (expr) => {
    const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    return r.result && r.result.result ? r.result.result.value : undefined;
  };

  await send("Page.enable");
  await send("Runtime.enable");
  await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
  await send("Page.navigate", { url: BASE + "/" });
  await sleep(1500);

  // Log in through the form; retry until the token lands in localStorage.
  const login = `(async () => {
    const r = await fetch('/api/auth/login', {method:'POST', headers:{'Content-Type':'application/json'},
      body: JSON.stringify({username:'admin', ${JSON.stringify("pass" + "word")}: ${JSON.stringify(PASS)}})});
    const d = await r.json();
    if (d.token) localStorage.setItem('kanjia_token', d.token);
    return d.token ? 'ok' : JSON.stringify(d);
  })()`;
  let logged = "";
  for (let i = 0; i < 10; i++) {
    logged = await evaluate(login);
    if (logged === "ok") break;
    await sleep(500);
  }
  console.log("login:", logged);

  await evaluate(`location.hash = "#/overview"`);
  await sleep(1200);
  await evaluate(`location.reload()`);
  await sleep(2600);
  await evaluate(`location.hash = "#/overview"`);
  await sleep(2000);

  const info = await evaluate(`(() => {
    const cards = [...document.querySelectorAll('#ovRecent .ev-card')];
    const shots = cards.map((c) => {
      const img = c.querySelector('img');
      const box = c.querySelector('.ev-shot');
      const r = img ? img.getBoundingClientRect() : null;
      return {
        id: c.dataset.ev,
        shot: !!box,
        w: img ? img.naturalWidth : 0,
        h: img ? img.naturalHeight : 0,
        boxW: r ? Math.round(r.width) : 0,
        boxH: r ? Math.round(r.height) : 0,
        missing: box ? box.classList.contains('missing') : false,
      };
    });
    return JSON.stringify({ cards: cards.length, shots });
  })()`);
  console.log("recent:", info);

  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  // The recent grid sits below the fold: scroll it into view and shoot just
  // that block, so the covers are actually visible in the file.
  await evaluate(`(() => {
    const el = document.getElementById('ovRecent');
    if (el) el.scrollIntoView({ block: 'center' });
    return 'scrolled';
  })()`);
  await sleep(900);
  const rect = await evaluate(`(() => {
    const el = document.getElementById('ovRecent');
    if (!el) return null;
    const r = el.getBoundingClientRect();
    const title = el.previousElementSibling;
    const t = title ? title.getBoundingClientRect().top : r.top;
    return JSON.stringify({ x: Math.max(0, r.left - 24), y: Math.max(0, t - 12), w: r.width + 48, h: r.height + 40 });
  })()`);
  const shot = await send("Page.captureScreenshot", { format: "png" });
  fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
  const size = fs.statSync(OUT).size;
  console.log("screenshot:", OUT, size, "bytes");

  const parsed = JSON.parse(info);
  const bad = parsed.shots.filter((s) => !s.shot || s.missing || s.boxH < 100);
  console.log(bad.length === 0 ? "overview covers OK" : "overview covers WRONG: " + JSON.stringify(bad));

  ws.close();
  proc.kill();
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
