// Mobile pass: emulate a 390x844 phone and look for horizontal overflow,
// unusable controls and pages that fail to render at all.
const http = require("http");
const os = require("os");
const fs = require("fs");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9333 + Math.floor(Math.random() * 300);
const OUT = process.env.KANJIA_SHOTS || "C:\\Users\\nick\\Documents\\micamera\\runs\\mobile";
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
  fs.mkdirSync(OUT, { recursive: true });
  const login = await post("/api/auth/login", { username: USER, password: PASS });
  const tok = JSON.parse(login.body).token;
  const child = spawn(CHROME, [
    "--headless=new", "--remote-debugging-port=" + PORT,
    "--user-data-dir=" + os.tmpdir() + "/kj-mobile-" + Date.now(),
    "--no-first-run", "--hide-scrollbars", "about:blank",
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
  await send("Emulation.setDeviceMetricsOverride", {
    width: 390, height: 844, deviceScaleFactor: 2, mobile: true,
  });
  await send("Page.navigate", { url: BASE + "/" });
  await sleep(1800);
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/overview"; location.reload();`);
  await sleep(4000);

  const pages = ["overview", "live", "playback", "events", "cameras", "settings"];
  const report = {};
  for (const p of pages) {
    await evl(`location.hash = "#/${p}"`);
    await sleep(p === "playback" ? 6000 : p === "events" ? 8000 : 3500);
    report[p] = await evl(`(() => {
      const de = document.documentElement;
      const inScroller = (n) => {
        for (let p = n.parentElement; p && p !== document.body; p = p.parentElement) {
          const ox = getComputedStyle(p).overflowX;
          if (ox === "auto" || ox === "scroll") return true;
        }
        return false;
      };
      const over = [...document.querySelectorAll("#view *")]
        .filter((n) => !inScroller(n) && n.getBoundingClientRect().right > de.clientWidth + 2)
        .slice(0, 4)
        .map((n) => n.tagName.toLowerCase() + (n.className ? "." + String(n.className).split(" ")[0] : ""));
      const small = [...document.querySelectorAll("#view button")]
        .filter((b) => b.getBoundingClientRect().height < 28).length;
      return {
        nodes: document.querySelectorAll("#view *").length,
        overflowX: de.scrollWidth > de.clientWidth ? de.scrollWidth - de.clientWidth : 0,
        offenders: over,
        tinyButtons: small,
      };
    })()`);
    const shot = await send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(`${OUT}\\${p}.png`, Buffer.from(shot.data, "base64"));
  }
  console.log(JSON.stringify({ report, errors }, null, 2));
  ws.close(); child.kill();
  process.exit(0);
})().catch((e) => { console.error(e); process.exit(1); });
