// Debug the settings view: dump rendered HTML and any console errors.
const http = require("http");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9333 + Math.floor(Math.random() * 300);

function post(path, body) {
  return new Promise((res, rej) => {
    const u = new URL(path, BASE);
    const req = http.request({ hostname: u.hostname, port: u.port, path: u.pathname, method: "POST", headers: { "Content-Type": "application/json" } }, (r) => {
      let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => res({ status: r.statusCode, body: d }));
    });
    req.on("error", rej); req.end(JSON.stringify(body));
  });
}

(async () => {
  const login = await post("/api/auth/login", { username: USER, password: PASS });
  const tok = JSON.parse(login.body).token;
  const child = spawn(CHROME, ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + require("os").tmpdir() + "/kj-set-" + Date.now(), "--no-first-run", "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
  const waitJson = (p) => new Promise((res, rej) => { const t = setInterval(() => http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => { let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => { clearInterval(t); res(JSON.parse(d)); }); }).on("error", () => {}), 200); });
  const targets = await waitJson("/json/list");
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  let id = 0; const pend = new Map(); const errors = [];
  const send = (method, params) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (m) => { const d = JSON.parse(m.data); if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); } else if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text); };
  await send("Runtime.enable");
  await send("Page.enable");
  await send("Page.navigate", { url: BASE + "/" });
  await new Promise((r) => setTimeout(r, 2500));
  await send("Runtime.evaluate", { expression: `localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/settings"; location.reload();` });
  await new Promise((r) => setTimeout(r, 5000));
  const out = await send("Runtime.evaluate", {
    expression: `(() => { const v = document.getElementById("view"); return JSON.stringify({ nodes: v ? v.querySelectorAll("*").length : -1, html: v ? v.innerHTML.slice(0, 700) : "", body: document.getElementById("setBody") ? document.getElementById("setBody").innerHTML.slice(0, 300) : null }); })()`,
    returnByValue: true,
  });
  console.log("errors:", JSON.stringify(errors));
  console.log(out.result.value);
  ws.close(); child.kill();
  process.exit(0);
})();
