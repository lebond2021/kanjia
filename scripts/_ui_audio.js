// UI check + screenshot: sound in the playback page and the storage switch.
//   KANJIA_PASS=... node scripts/_ui_audio.js
// Asserts the playback controls carry a mute button that flips and persists,
// and that the settings page renders the audio checkbox and saves it.
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9391);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUT = path.resolve(process.env.OUT || "runs/audio/playback-mute.png");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " — " + detail : ""}`);
}

async function main() {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-audio-" + Date.now()),
    "--no-first-run", "--window-size=1440,1000", "about:blank"], { stdio: "ignore" });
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

    // Playback: the button exists, flips the label, and both videos follow.
    await evalJs(`location.hash = "#/playback"`);
    let ready = false;
    for (let i = 0; i < 40; i++) {
      await sleep(500);
      ready = await evalJs(`!!document.querySelector("#pbMute")`);
      if (ready) break;
    }
    check("playback has a mute button", ready);
    const before = await evalJs(`document.querySelector("#pbMute").textContent.trim()`);
    check("starts muted", before.includes("静音"), before);
    const after = await evalJs(`(() => { document.querySelector("#pbMute").click();
      return { label: document.querySelector("#pbMute").textContent.trim(),
               muted: document.querySelector("#pbA").muted,
               stored: localStorage.getItem("kanjia_pb_muted") }; })()`);
    check("click unmutes both videos", after.muted === false, JSON.stringify(after));
    check("label follows the state", after.label.includes("有声"), after.label);
    check("choice is remembered", after.stored === "0", String(after.stored));

    const shot = await send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
    check("screenshot written", fs.existsSync(OUT), `${OUT} ${fs.statSync(OUT).size} B`);

    // Settings: the switch is there, reads true, and saves without error.
    await evalJs(`location.hash = "#/settings?sec=rec"`);
    let has = false;
    for (let i = 0; i < 40; i++) {
      await sleep(400);
      has = await evalJs(`!!document.querySelector("#sAudio")`);
      if (has) break;
    }
    check("settings has the audio switch", has);
    const on = await evalJs(`document.querySelector("#sAudio").checked`);
    check("switch reflects storage.audio", on === true, String(on));

    const token = await evalJs(`localStorage.getItem("kanjia_token")||""`);
    const readCfg = async () => {
      let last;
      for (let i = 0; i < 5; i++) {
        try {
          const r = await fetch(`${BASE}/api/settings`, { headers: { Authorization: "Bearer " + token } });
          return await r.json();
        } catch (e) {
          last = e;
          await sleep(600);
        }
      }
      throw last;
    };

    // Saving the storage block restarts the service (~3 s). Wait for the new
    // process before believing anything it says.
    const waitRestart = async () => {
      await sleep(3500);
      for (let i = 0; i < 20; i++) {
        try {
          const r = await fetch(`${BASE}/api/version`);
          if (r.ok) { await r.json(); await sleep(800); return; }
        } catch { /* still down */ }
        await sleep(500);
      }
    };

    await evalJs(`(() => { const b = document.querySelector("#sAudio"); b.checked = false;
      document.querySelector("#sSave").click(); return true; })()`);
    await waitRestart();
    const off = await readCfg();
    check("saving off reaches the server", off.audio === false, JSON.stringify(off.audio));

    await evalJs(`location.hash = "#/settings?sec=rec"`);
    for (let i = 0; i < 40; i++) { await sleep(400); if (await evalJs(`!!document.querySelector("#sAudio")`)) break; }
    await evalJs(`(() => { const b = document.querySelector("#sAudio"); b.checked = true;
      document.querySelector("#sSave").click(); return true; })()`);
    await waitRestart();
    const back = await readCfg();
    check("saving back on reaches the server", back.audio === true, JSON.stringify(back.audio));

    const errs = await evalJs(`window.__errs`);
    check("no page errors", Array.isArray(errs) && errs.length === 0, JSON.stringify(errs));
  } finally {
    child.kill();
  }
  const bad = results.filter((r) => !r.ok);
  console.log(bad.length ? `FAILED ${bad.length}/${results.length}` : `all ${results.length} checks passed`);
  process.exit(bad.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
