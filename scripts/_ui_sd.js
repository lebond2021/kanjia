// UI check + screenshots: the SD-card page.
//   KANJIA_PASS=... node scripts/_ui_sd.js
//
// Playback takes the camera's live session, so the first frame can take a few
// seconds: the runtime stops the live pipeline, waits for the camera to release
// it, then dials again.
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9399);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUTDIR = path.resolve(process.env.OUTDIR || "runs/sd");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " — " + detail : ""}`);
}

async function main() {
  fs.mkdirSync(OUTDIR, { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-sd-" + Date.now()),
    "--no-first-run", "--autoplay-policy=no-user-gesture-required",
    "--window-size=1440,1000", "about:blank"], { stdio: "ignore" });
  try {
    await sleep(2500);
    const list = await (await fetch(`${CDP}/json/list`)).json();
    const page = list.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    const ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
    };
    const send = (method, params = {}) => new Promise((res) => {
      const mid = ++id; pending.set(mid, res); ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJs = async (expr) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.result && r.result.exceptionDetails) {
        throw new Error(r.result.exceptionDetails.text + " " + JSON.stringify(r.result.exceptionDetails.exception));
      }
      return r.result?.result?.value;
    };
    const shot = async (name) => {
      const r = await send("Page.captureScreenshot", { format: "png" });
      const file = path.join(OUTDIR, name);
      fs.writeFileSync(file, Buffer.from(r.result.data, "base64"));
      return file;
    };

    await send("Page.enable"); await send("Runtime.enable");
    await send("Page.addScriptToEvaluateOnNewDocument", {
      source: "window.__errs=[];addEventListener('error',e=>window.__errs.push(String(e.message)));" +
        "addEventListener('unhandledrejection',e=>window.__errs.push(String(e.reason&&e.reason.message||e.reason)));",
    });
    await send("Page.navigate", { url: `${BASE}/` });
    await sleep(2000);
    for (let i = 0; i < 5; i++) {
      await evalJs(`(() => { const u=document.querySelector("#loginUser"),p=document.querySelector("#loginPass");
        if(!u||!p) return false; u.value="admin"; p.value=${JSON.stringify(PASS)};
        document.querySelector("#loginForm").dispatchEvent(new Event("submit",{cancelable:true,bubbles:true})); return true; })()`);
      await sleep(1500);
      if (await evalJs(`localStorage.getItem("kanjia_token")||""`)) break;
    }

    const tab = await evalJs(`(() => { const a=document.querySelector('#nav a[data-tab="sd"]');
      return a ? a.textContent.trim() : ""; })()`);
    check("nav has an SD tab", tab.includes("SD"), tab);

    await evalJs(`location.hash = "#/sd"`);
    let rows = 0;
    for (let i = 0; i < 40; i++) {
      await sleep(400);
      rows = await evalJs(`document.querySelectorAll("#sdRows tr[data-i]").length`);
      if (rows > 0) break;
    }
    check("segment list has rows", rows > 0, `rows=${rows}`);

    const days = await evalJs(`[...document.querySelectorAll("#sdDay option")].map(o=>o.value)`);
    check("day picker is filled", days.length > 0, JSON.stringify(days.slice(0, 3)));

    const first = await evalJs(`(() => { const t=document.querySelector("#sdRows tr[data-i]");
      return t ? [...t.children].slice(0,3).map(td=>td.textContent.trim()) : []; })()`);
    check("row shows start, length, kind", first.length === 3 && /^(\d\d-\d\d )?\d\d:\d\d:\d\d$/.test(first[0] || ""), JSON.stringify(first));

    await evalJs(`(() => { const b=document.querySelector("#sdRows [data-play]");
      if(!b) return false; b.click(); return true; })()`);
    const src = await evalJs(`(() => { const v=document.querySelector("#sdVideo"); return v ? v.getAttribute("src") : ""; })()`);
    check("player opens on the SD stream", src.includes("/api/sd/") && src.includes("from=") && src.includes("speed="), src.slice(0, 120));

    let state = null;
    for (let i = 0; i < 50; i++) {
      await sleep(600);
      state = await evalJs(`(() => { const v=document.querySelector("#sdVideo");
        if(!v) return null; return { rs:v.readyState, t:v.currentTime, w:v.videoWidth, h:v.videoHeight, err:v.error?v.error.code:0 }; })()`);
      if (state && state.t > 1 && state.w > 0) break;
    }
    check("video is decoding frames", !!state && state.t > 1 && state.w > 0,
      state ? `t=${state.t.toFixed(2)} ${state.w}x${state.h} err=${state.err}` : "no video element");

    const shot1 = await shot("sd-play.png");
    console.log("shot", shot1, fs.statSync(shot1).size);

    await evalJs(`(() => { const b=document.querySelector('#sdSpeed [data-s="1"]');
      if(!b) return false; b.click(); return true; })()`);
    await sleep(1200);
    const src1 = await evalJs(`(() => { const v=document.querySelector("#sdVideo"); return v ? v.getAttribute("src") : ""; })()`);
    check("speed switch rebuilds the stream", src1.includes("speed=1"), src1.slice(-60));

    const errs = await evalJs(`window.__errs || []`);
    check("no page errors", (errs || []).length === 0, JSON.stringify(errs || []));
  } finally {
    child.kill();
  }
  const bad = results.filter((r) => !r.ok);
  console.log(`\n${results.length - bad.length}/${results.length} passed`);
  process.exit(bad.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
