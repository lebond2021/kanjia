// Live view diagnosis: open #/live with a real (headless) browser, wait, report
// per-video state and every network/console problem.
const { spawn } = require("child_process");
const http = require("http");
const os = require("os");

const BASE = "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = 9700 + Math.floor(Math.random() * 200);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function login() {
  return new Promise((res, rej) => {
    const body = JSON.stringify({ username: "admin", password: PASS });
    const r = http.request({ host: "192.168.50.20", port: 8600, path: "/api/auth/login", method: "POST", headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(body) } }, (resp) => {
      let d = ""; resp.on("data", (c) => (d += c)); resp.on("end", () => { try { res(JSON.parse(d).token); } catch (e) { rej(new Error("login " + resp.statusCode + " " + d)); } });
    });
    r.on("error", rej); r.end(body);
  });
}

(async () => {
  const tok = await login();
  const child = spawn(CHROME, ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-live-" + Date.now(), "--autoplay-policy=no-user-gesture-required", "--no-first-run", "about:blank"], { stdio: "ignore" });
  const getJ = (p) => new Promise((res, rej) => http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => { let d = ""; r.on("data", (c) => (d += c)); r.on("end", () => res(d)); }).on("error", rej));
  let target = null;
  for (let i = 0; i < 80 && !target; i++) { try { target = JSON.parse(await getJ("/json/list")).find((x) => x.type === "page"); } catch (_) { await sleep(250); } }
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  let id = 0; const pend = new Map(); const problems = [];
  const send = (m, p) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); return; }
    if (d.method === "Runtime.exceptionThrown") problems.push("EXC " + (d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text).slice(0, 200));
    if (d.method === "Runtime.consoleAPICalled" && d.params.type === "error") problems.push("console " + d.params.args.map((a) => a.value).join(" ").slice(0, 200));
    if (d.method === "Network.loadingFailed") problems.push("netfail " + d.params.errorText + " " + (d.params.type || ""));
  };
  await send("Runtime.enable"); await send("Network.enable"); await send("Page.enable");
  await send("Runtime.evaluate", { expression: `localStorage.setItem("kanjia_token", ${JSON.stringify(tok)})` });
  await send("Page.navigate", { url: BASE + "/#/live" });
  await sleep(1500);

  const probe = `JSON.stringify({
    videos: [...document.querySelectorAll("video")].map(v => ({rs: v.readyState, w: v.videoWidth, t: +v.currentTime.toFixed(1), err: v.error && v.error.code, msg: v.error && v.error.message, src: v.currentSrc.slice(-60), paused: v.paused})),
    states: [...document.querySelectorAll("[data-role=state]")].map(e => e.textContent.trim()),
    toasts: [...document.querySelectorAll(".toast")].map(e => e.textContent.trim()).slice(0,6), body: document.body.innerText.slice(0,300), hash: location.hash
  })`;
  for (const wait of [3000, 6000, 6000]) {
    await sleep(wait);
    const r = await send("Runtime.evaluate", { expression: probe, returnByValue: true });
    console.log(`t+${wait}`, r.result.value);
  }
  console.log("problems", JSON.stringify(problems.slice(0, 12), null, 1));
  ws.close(); child.kill(); process.exit(0);
})();

