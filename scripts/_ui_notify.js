// Check the notification card: the two probe buttons must exist and a failed
// probe must surface a readable message instead of throwing.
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
    "--user-data-dir=" + os.tmpdir() + "/kj-notify-" + Date.now(),
    "--no-first-run", "about:blank",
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
  await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/settings"; location.reload();`);
  await sleep(4500);

  await evl(`document.querySelector('#setNav a[data-sec="hook"]').click()`);
  await sleep(900);
  const buttons = await evl(`JSON.stringify({ hook: !!document.querySelector("#hTestHook"), mqtt: !!document.querySelector("#hTestMqtt"), save: !!document.querySelector("#hSave") })`);
  await evl(`document.querySelector("#hTestHook").click()`);
  await sleep(1600);
  const msg = await evl(`document.querySelector("#hTestMsg") ? document.querySelector("#hTestMsg").textContent : ""`);

  console.log(JSON.stringify({ buttons, msg, errors }, null, 1));
  ws.close(); child.kill();
  process.exit(errors.length ? 1 : 0);
})();
