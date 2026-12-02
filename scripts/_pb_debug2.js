// Debug: why does frame step jump backwards on a transcoded stream?
const http = require("http");
const { spawn } = require("child_process");

const PORT = 9444;
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function token() {
  const r = await fetch(`${BASE}/api/auth/login`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ username: "admin", password: PASS }),
  });
  const j = await r.json();
  return j.token;
}

function cdp(ws) {
  let id = 0;
  const waiting = new Map();
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    if (m.id && waiting.has(m.id)) {
      const { resolve, reject } = waiting.get(m.id);
      waiting.delete(m.id);
      m.error ? reject(new Error(m.error.message)) : resolve(m.result);
    }
  };
  return (method, params = {}) =>
    new Promise((resolve, reject) => {
      const mid = ++id;
      waiting.set(mid, { resolve, reject });
      ws.send(JSON.stringify({ id: mid, method, params }));
    });
}

(async () => {
  const tok = await token();
  const recs = await (
    await fetch(`${BASE}/api/recordings?limit=1`, { headers: { authorization: `Bearer ${tok}` } })
  ).json();
  const seg = (recs.segments || [])[0];
  const t = seg.start_ms - 5000;

  const profile = `${require("os").tmpdir()}\\kj-pbdbg-${Date.now()}`;
  const chrome = spawn(CHROME, [
    "--headless=new",
    "--remote-debugging-port=9445",
    `--user-data-dir=${profile}`,
    "--autoplay-policy=no-user-gesture-required",
    "--no-first-run",
    "--window-size=1440,900",
    "about:blank",
  ]);
  await sleep(1500);
  const list = await (await fetch("http://127.0.0.1:9445/json/list")).json();
  const page = list.find((x) => x.type === "page");
  const WebSocket = globalThis.WebSocket;
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  const send = cdp(ws);
  send("Page.enable");
  send("Runtime.enable");
  send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });

  const url = `${BASE}/#/playback?lens=${encodeURIComponent(seg.lens_id)}&day=${new Date(seg.start_ms).toISOString().slice(0, 10)}&t=${t}`;
  await send("Page.navigate", { url, waitUntil: "load" });
  await sleep(800);
  await send("Runtime.evaluate", {
    expression: `localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.reload();`,
  });
  await sleep(7000);

  const js = async (expr) => {
    const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    return r.result && r.result.value;
  };

  const show = async (tag) => console.log(tag, JSON.stringify(await js("window.__pbState && window.__pbState()")));

  await show("start");
  await js(`(async()=>{const b=document.getElementById("pbPlay");const v=Array.from(document.querySelectorAll("#pbStage video")).find(x=>x.currentSrc);if(v&&!v.paused)b.click();await new Promise(r=>setTimeout(r,300));})()`);
  await show("paused");
  await js(`document.getElementById("pbFrameFwd").click()`);
  await sleep(1800);
  await show("after-fwd");
  await js(`document.getElementById("pbFrameFwd").click()`);
  await sleep(1800);
  await show("after-fwd2");

  chrome.kill();
  ws.close();
  process.exit(0);
})().catch((e) => {
  console.error("ERR", e.message);
  process.exit(1);
});
