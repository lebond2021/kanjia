// Focused debug: why does the events grid stay on skeletons in mobile emulation?
const http = require("http");
const os = require("os");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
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
  const tok = JSON.parse((await post("/api/auth/login", { username: "admin", password: PASS })).body).token;
  const child = spawn(CHROME, [
    "--headless=new", "--remote-debugging-port=" + PORT,
    "--user-data-dir=" + os.tmpdir() + "/kj-ev-" + Date.now(), "--no-first-run", "about:blank",
  ], { stdio: "ignore" });
  const waitJson = (p) => new Promise((res) => {
    const t = setInterval(() => http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => {
      let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => { clearInterval(t); res(JSON.parse(d)); });
    }).on("error", () => {}), 200);
  });
  const targets = await waitJson("/json/list");
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  let id = 0; const pend = new Map(); const net = []; const errs = [];
  const send = (m, p) => new Promise((r) => { const i = ++id; pend.set(i, r); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); return; }
    if (d.method === "Network.responseReceived" && d.params.response.url.includes("/api/")) {
      net.push({ url: d.params.response.url.replace(BASE, ""), status: d.params.response.status });
    }
    if (d.method === "Network.loadingFailed") net.push({ failed: d.params.errorText, type: d.params.type });
    if (d.method === "Runtime.exceptionThrown") errs.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
    if (d.method === "Runtime.consoleAPICalled" && d.params.type === "error") {
      errs.push(d.params.args.map((a) => a.value || a.description || "").join(" "));
    }
  };
  const evl = async (e) => (await send("Runtime.evaluate", { expression: e, returnByValue: true, awaitPromise: true })).result?.value;

  await send("Runtime.enable"); await send("Page.enable"); await send("Network.enable");
  await send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  await send("Page.navigate", { url: BASE + "/" });
  await sleep(1500);
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/events"; location.reload();`);
  await sleep(9000);

  const state = await evl(`(() => ({
    cards: document.querySelectorAll("#evGrid .ev-card").length,
    skel: document.querySelectorAll("#evGrid .skeleton").length,
    gridHTML: (document.querySelector("#evGrid") || {}).childElementCount,
    count: (document.querySelector("#evCount") || {}).textContent,
    sentinel: !!document.querySelector("#evSentinel"),
    density: (document.querySelector("#evDenCanvas") || {}).width,
    viewErr: (document.querySelector("#view .empty") || {}).textContent || null,
    kids: [...(document.querySelector("#evGrid")?.children || [])].slice(0, 12).map((n) => n.className || n.tagName),
    skelKids: [...(document.querySelector("#evGrid")?.children || [])].filter((n) => n.querySelector(".skeleton")).length,
    denPainted: (() => {
      const cv = document.querySelector("#evDenCanvas");
      if (!cv || !cv.width) return -1;
      const g = cv.getContext("2d");
      const px = g.getImageData(0, 0, cv.width, cv.height).data;
      let n = 0;
      for (let i = 3; i < px.length; i += 4) if (px[i] > 8) n++;
      return n;
    })(),
  }))()`);

  console.log(JSON.stringify({ state, net: net.slice(-14), errs }, null, 2));
  ws.close(); child.kill(); process.exit(0);
})().catch((e) => { console.error(e); process.exit(1); });
