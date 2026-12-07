// UI check: the adaptive ladder on the live page.
//   KANJIA_PASS=... node scripts/_ui_abr.js
//
// Throttling the network is the only honest way to prove ABR works: the player
// has to notice a 700 kbit/s link and drop a rung on its own.
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9396);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUTDIR = path.resolve(process.env.OUTDIR || "runs/abr");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " — " + detail : ""}`);
}

async function main() {
  fs.mkdirSync(OUTDIR, { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-abr-" + Date.now()),
    "--no-first-run", "--window-size=1440,1000",
    "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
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
    // Downstream cap in bytes/s; 0 disables throttling.
    const throttle = (bytesPerSec) => send("Network.emulateNetworkConditions", {
      offline: false,
      latency: bytesPerSec ? 60 : 0,
      downloadThroughput: bytesPerSec,
      uploadThroughput: bytesPerSec || -1,
    });

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Network.enable");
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

    await evalJs(`location.hash = "#/live"; true`);
    await sleep(2500);

    const options = await evalJs(`[...document.querySelectorAll("#lvQuality option")].map(o => o.value)`);
    check("quality select offers auto", options.includes("auto"), options.join(","));

    await evalJs(`(() => { const s = document.querySelector("#lvQuality"); s.value = "auto";
      s.dispatchEvent(new Event("change")); return true; })()`);
    await sleep(9000);

    const badge = () => evalJs(`document.querySelector("#lvCodec")?.textContent || ""`);
    const playing = () => evalJs(`(() => {
      const vs = [...document.querySelectorAll("#lvGrid video")];
      return vs.map(v => ({ rs: v.readyState, t: +v.currentTime.toFixed(2), h: v.videoHeight }));
    })()`);
    // the pool owns the players; this is where the real rung lives
    const rungs = () => evalJs(`(() => {
      const p = window.__pool;
      if (!p) return [];
      return [...p.entries.values()].map(e => ({ h: e.player.height, s: e.player.state, a: !!e.player.adaptive }));
    })()`);
    const waitRung = async (want, tries) => {
      for (let i = 0; i < tries; i++) {
        const rs = await rungs();
        if (rs.some((r) => r.h === want)) return rs;
        await sleep(2000);
      }
      return rungs();
    };

    const start = await badge();
    const first = await playing();
    const startRungs = await rungs();
    check("auto starts on the 720 rung", /自动 · 720p/.test(start), start);
    check("the pooled player is adaptive at 720", startRungs.some((r) => r.a && r.h === 720), JSON.stringify(startRungs));
    check("a tile is actually playing", first.some((v) => v.rs >= 2 && v.t > 0.3), JSON.stringify(first));
    await shot("auto-720.png");

    // 700 kbit/s: less than the 720 rung costs, more than 480 needs.
    await throttle(700 * 1024 / 8);
    let dropped = "";
    for (let i = 0; i < 12; i++) {
      await sleep(4000);
      dropped = await badge();
      if (/480p/.test(dropped)) break;
    }
    check("a slow link drops the rung", /自动 · 480p/.test(dropped), dropped);
    const lowRungs = await waitRung(480, 8);
    check("the player actually switched to 480", lowRungs.some((r) => r.h === 480), JSON.stringify(lowRungs));
    await shot("auto-480.png");

    await throttle(0);
    const upRungs = await waitRung(720, 45);
    check("a fast link climbs back", upRungs.some((r) => r.h === 720), JSON.stringify(upRungs));
    const climbed = await badge();
    await shot("auto-back.png");

    const errs = await evalJs(`window.__errs || []`);
    check("no page errors", errs.length === 0, JSON.stringify(errs));
  } finally {
    child.kill();
  }
  const bad = results.filter((r) => !r.ok);
  console.log(`\n${results.length - bad.length}/${results.length} checks passed`);
  if (bad.length) process.exitCode = 1;
}

main().catch((e) => { console.error(e); process.exit(1); });
