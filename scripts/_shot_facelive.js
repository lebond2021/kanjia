// Screenshot of the face section with the "用当前画面试一次" result rendered.
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = 9354;
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUT = path.join(process.cwd(), "runs", "faces", "live-test.png");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-" + Date.now()), "--no-first-run",
    "--window-size=1440,1000", "about:blank"], { stdio: "ignore" });
  await sleep(2500);
  const list = await (await fetch(`${CDP}/json/list`)).json();
  const page = list.find((t) => t.type === "page");
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((r) => (ws.onopen = r));
  let id = 0; const pend = new Map();
  ws.onmessage = (e) => { const m = JSON.parse(e.data); if (pend.has(m.id)) { pend.get(m.id)(m); pend.delete(m.id); } };
  const send = (method, params = {}) => new Promise((r) => { const i = ++id; pend.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
  const js = async (expr) => (await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true })).result?.result?.value;

  await send("Page.enable");
  await send("Page.navigate", { url: BASE + "/" });
  await sleep(1800);
  await js(`(() => {
    const u = document.querySelector("#loginUser"), p = document.querySelector("#loginPass");
    if (!u) return "no form";
    u.value = "admin"; p.value = ${JSON.stringify(PASS)};
    document.querySelector("#loginForm").dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    return "submitted";
  })()`);
  await sleep(3000);
  await js(`location.hash = "#/settings?sec=face"`);
  await sleep(2500);
  await js(`document.querySelector("#ftLive")?.click()`);
  for (let i = 0; i < 20; i++) {
    await sleep(400);
    const t = await js(`(document.querySelector("#ftOut")?.innerText || "")`);
    if (t && !/抓取画面并识别/.test(t)) break;
  }
  await sleep(600);
  const shot = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
  fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
  console.log("saved", OUT, fs.statSync(OUT).size, "bytes");
  console.log("result:", JSON.stringify(await js(`(document.querySelector("#ftOut")?.innerText || "").slice(0,120)`)));
  ws.close(); child.kill();
})().catch((e) => { console.error("ERR", e.message); process.exitCode = 1; });
