// Verifies the "用当前画面试一次" button: it must grab a frame and report either
// faces or a plain-language empty state. ASCII assertions only.
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = 9352;
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function targets() {
  const r = await fetch(`${CDP}/json/list`);
  return r.json();
}

async function main() {
  const child = spawn(CHROME, [
    "--headless=new",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-facelive-" + Date.now()),
    "--no-first-run",
    "--window-size=1440,900",
    "about:blank",
  ], { stdio: "ignore" });
  await sleep(2500);

  const login = await fetch(`${BASE}/api/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username: "admin", password: PASS }),
  });
  const tok = await login.json();
  if (!tok.token) throw new Error(`login failed ${login.status} ${JSON.stringify(tok)}`);
  console.log("login ok");

  const list = await targets();
  const page = list.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
  if (!page) throw new Error("no page target");
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  let id = 0;
  const pending = new Map();
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
  };
  const send = (method, params = {}) => new Promise((res) => {
    const mid = ++id;
    pending.set(mid, res);
    ws.send(JSON.stringify({ id: mid, method, params }));
  });
  const evalJs = async (expr) => {
    const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.result?.exceptionDetails) throw new Error(r.result.exceptionDetails.text);
    return r.result?.result?.value;
  };

  await send("Page.enable");
  await send("Page.navigate", { url: `${BASE}/` });
  await sleep(1800);
  await evalJs(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok.token)})`);
  await send("Page.navigate", { url: `${BASE}/#/settings?sec=face` });
  await sleep(2000);

  // A fresh browser has no session cookie, so the app still shows the login
  // card even with a token in localStorage. Log in through the form.
  const needLogin = await evalJs(`!!document.querySelector("#loginUser")`);
  if (needLogin) {
    await evalJs(`(() => {
      const u = document.querySelector("#loginUser"), p = document.querySelector("#loginPass");
      u.value = "admin"; p.value = ${JSON.stringify(PASS)};
      document.querySelector("#loginForm").dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      return "submitted";
    })()`);
    await sleep(3000);
  }
  await evalJs(`location.hash = "#/settings?sec=face"`);
  await sleep(2500);

  const ready = await evalJs(`!!document.querySelector("#ftLive")`);
  console.log(ready ? "live button renders" : "FAIL live button missing");

  const clicked = await evalJs(`(() => { const b = document.querySelector("#ftLive"); if (!b) return "no button"; b.click(); return "clicked"; })()`);
  console.log("click:", clicked);

  let text = "";
  for (let i = 0; i < 20; i++) {
    await sleep(500);
    text = await evalJs(`(document.querySelector("#ftOut")?.innerText || "").trim()`);
    if (text && !/抓取画面并识别/.test(text)) break;
  }
  console.log("result:", JSON.stringify(text.slice(0, 200)));
  const ok = /陌生人|没有检测到人脸|badge/.test(text);
  console.log(ok ? "live frame produced a verdict" : "FAIL no verdict rendered");

  const errs = await evalJs(`(window.__errs||[]).length`);
  console.log("page errors:", errs);
  ws.close();
  child.kill();
  if (!ok) process.exitCode = 1;
}

main().catch((e) => { console.error("ERROR", e.message); process.exitCode = 1; });
