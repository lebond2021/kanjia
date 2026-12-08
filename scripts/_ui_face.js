// UI check: the face verdict on an event card, and the suggestion picker.
//   KANJIA_PASS=... node scripts/_ui_face.js
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9397);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUTDIR = path.resolve(process.env.OUTDIR || "runs/face/ui");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " — " + detail : ""}`);
}

async function main() {
  fs.mkdirSync(OUTDIR, { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-face-" + Date.now()),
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

    // 1. An event with a verdict must say so on the card.
    await evalJs(`location.hash = "#/events"`);
    let why = "";
    for (let i = 0; i < 40; i++) {
      await sleep(400);
      why = await evalJs(`(() => { const el=document.querySelector(".ev-type .ev-why");
        return el ? el.textContent.trim() : ""; })()`);
      if (why) break;
    }
    check("event card explains the face verdict", why.startsWith("人脸"), why);
    await shot("events-why.png");

    // 2. The person dialog can pull a batch of suggestions.
    await evalJs(`location.hash = "#/settings"`);
    await sleep(1200);
    // Settings opens on the first section; the face tab has to be clicked.
    await evalJs(`(() => { const a=document.querySelector('a[data-sec="face"]'); if(a) a.click(); return !!a; })()`);
    let ready = false;
    for (let i = 0; i < 40; i++) {
      await sleep(400);
      ready = await evalJs(`!!document.querySelector("[data-face-list]")`);
      if (ready) break;
    }
    check("settings lists people with a face button", ready, "");
    if (ready) {
      await evalJs(`(() => { const b=document.querySelector("[data-face-list]"); b.click(); return true; })()`);
      await sleep(900);
      const hasBtn = await evalJs(`!!document.querySelector("#flSuggest")`);
      check("the face list offers a suggestion picker", hasBtn, "");
      if (hasBtn) {
        await evalJs(`(() => { document.querySelector("#flSuggest").click(); return true; })()`);
        let items = 0;
        for (let i = 0; i < 40; i++) {
          await sleep(400);
          items = await evalJs(`document.querySelectorAll("#sgGrid .face-item").length`);
          if (items > 0) break;
        }
        const empty = await evalJs(`(() => { const e=document.querySelector("#sgGrid .empty"); return e?e.textContent.trim():""; })()`);
        check("suggestions arrive", items > 0 || empty.length > 0, items ? `${items} items` : empty.slice(0, 40));
        if (items > 0) {
          await evalJs(`(() => { const b=document.querySelector("#sgGrid .face-item"); b.click(); return true; })()`);
          await sleep(300);
          const label = await evalJs(`document.querySelector("#sgGo").textContent.trim()`);
          const disabled = await evalJs(`document.querySelector("#sgGo").disabled`);
          check("picking one enables the batch button", label.includes("1") && !disabled, label);
          await shot("suggest.png");
        }
      }
    }

    const errs = await evalJs(`window.__errs || []`);
    check("no page errors", (errs || []).length === 0, JSON.stringify(errs));

    const failed = results.filter((r) => !r.ok);
    console.log(`\n${results.length - failed.length}/${results.length} passed`);
    process.exitCode = failed.length ? 1 : 0;
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
