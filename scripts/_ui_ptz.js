// Live page: the PTZ button must appear on supported lenses and open a panel.
const http = require("http");
const os = require("os");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9800 + Math.floor(Math.random() * 150);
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
  const child = spawn(CHROME, ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-ptz-" + Date.now(), "--no-first-run", "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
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
  await sleep(1600);
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/live"; location.reload();`);
  await sleep(7000);

  const before = await evl(`JSON.stringify({
    tiles: document.querySelectorAll(".tile").length,
    ptzButtons: document.querySelectorAll('[data-act="ptz"]').length,
    visible: [...document.querySelectorAll('[data-act="ptz"]')].filter((b) => !b.classList.contains("hide")).length,
  })`);

  const clicked = await evl(`(() => { const b = [...document.querySelectorAll('[data-act="ptz"]')].find((x) => !x.classList.contains("hide")); if (!b) return "none"; b.click(); return "ok"; })()`);
  await sleep(900);
  const panel = await evl(`JSON.stringify({
    modal: !!document.querySelector(".modal"),
    presets: document.querySelectorAll("[data-preset]").length,
    hasTrack: !!document.querySelector("#ptzTrack"),
    hasCal: !!document.querySelector("#ptzCal"),
    title: document.querySelector(".modal h3")?.textContent || "",
  })`);
  await evl(`(() => { const b = document.querySelector('[data-preset="0"]'); if (b) b.click(); })()`);
  await sleep(1500);
  const msg = await evl(`document.querySelector("#ptzMsg")?.textContent || ""`);

  console.log("before:", before);
  console.log("click:", clicked);
  console.log("panel:", panel);
  console.log("msg:", msg);
  console.log("errors:", JSON.stringify(errors));
  ws.close(); child.kill();
  process.exit(errors.length ? 1 : 0);
})();
