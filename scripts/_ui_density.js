// Events page: the density strip must paint, filter the list on click, and clear.
const http = require("http");
const os = require("os");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9700 + Math.floor(Math.random() * 200);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function login() {
  return new Promise((res, rej) => {
    const u = new URL("/api/auth/login", BASE);
    const req = http.request({ hostname: u.hostname, port: u.port, path: u.pathname, method: "POST", headers: { "Content-Type": "application/json" } }, (r) => {
      let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => res(JSON.parse(d).token));
    });
    req.on("error", rej); req.end(JSON.stringify({ username: "admin", password: PASS }));
  });
}

(async () => {
  const tok = await login();
  const child = spawn(CHROME, ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-ev-" + Date.now(), "--no-first-run", "about:blank"], { stdio: "ignore" });
  const waitJson = (p) => new Promise((res) => {
    const t = setInterval(() => http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => {
      let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => { clearInterval(t); res(JSON.parse(d)); });
    }).on("error", () => {}), 200);
  });
  const targets = await waitJson("/json/list");
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  let id = 0; const pend = new Map(); const errors = [];
  const send = (m, p) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (msg) => {
    const d = JSON.parse(msg.data);
    if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); }
    else if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
  };
  const evl = async (expr) => { const r = await send("Runtime.evaluate", { expression: expr, returnByValue: true, awaitPromise: true }); return r.result ? r.result.value : undefined; };

  await send("Runtime.enable"); await send("Page.enable");
  await send("Page.navigate", { url: BASE + "/" });
  await sleep(1800);
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/events"; location.reload();`);
  await sleep(5000);

  const before = await evl(`JSON.stringify({
    canvas: !!document.querySelector("#evDenCanvas"),
    painted: (() => { const c = document.querySelector("#evDenCanvas"); if (!c) return 0; const g = c.getContext("2d"); const d = g.getImageData(0, 0, c.width, c.height).data; let n = 0; for (let i = 3; i < d.length; i += 4) if (d[i]) n++; return n; })(),
    title: document.querySelector("#evDenTitle")?.textContent || "",
    count: document.querySelector("#evCount")?.textContent || "",
    cards: document.querySelectorAll(".ev-card").length,
  })`);

  const box = await evl(`(() => { const c = document.querySelector("#evDenCanvas"); const r = c.getBoundingClientRect(); return JSON.stringify({x: r.left + r.width * 0.72, y: r.top + r.height / 2}); })()`);
  const { x, y } = JSON.parse(box);
  await send("Input.dispatchMouseEvent", { type: "mousePressed", x, y, button: "left", clickCount: 1 });
  await send("Input.dispatchMouseEvent", { type: "mouseReleased", x, y, button: "left", clickCount: 1 });
  await sleep(2200);

  const after = await evl(`JSON.stringify({
    count: document.querySelector("#evCount")?.textContent || "",
    cards: document.querySelectorAll(".ev-card").length,
    clearShown: !document.querySelector("#evDenClear").classList.contains("hide"),
  })`);

  await evl(`document.querySelector("#evDenClear").click()`);
  await sleep(1800);
  const cleared = await evl(`JSON.stringify({ count: document.querySelector("#evCount")?.textContent || "", clearShown: !document.querySelector("#evDenClear").classList.contains("hide") })`);

  console.log("before:", before);
  console.log("after click:", after);
  console.log("cleared:", cleared);
  console.log("errors:", JSON.stringify(errors));
  ws.close(); child.kill();
  process.exit(errors.length ? 1 : 0);
})();
