// UI check + screenshot: the playback preview strip.
//   KANJIA_PASS=... node scripts/_ui_strip.js
// Asserts the strip loads as an image, the hint goes away, and hovering the
// timeline moves the cursor and names the two-hour cell under it.
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9389);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUT = path.resolve(process.env.OUT || "runs/strips/playback-strip.png");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " — " + detail : ""}`);
}

async function main() {
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-strip-" + Date.now()),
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
    await evalJs(`location.hash = "#/playback"`);
    // The strip is one request per day; a cold build is a dozen ffmpeg seeks.
    let loaded = false;
    for (let i = 0; i < 60; i++) {
      await sleep(700);
      loaded = await evalJs(`(() => { const img=document.querySelector("#pbStrip");
        return !!(img && img.naturalWidth > 0 && !img.classList.contains("hide")); })()`);
      if (loaded) break;
    }
    check("the strip loads as an image", loaded);

    const geo = await evalJs(`(() => { const img=document.querySelector("#pbStrip");
      return img ? { w: img.naturalWidth, h: img.naturalHeight, cells: Math.round(img.naturalWidth/160) } : null; })()`);
    check("it is a row of 160x90 cells", !!geo && geo.h === 90 && geo.cells >= 4, geo && `${geo.w}x${geo.h}, ${geo.cells} cells`);

    check("the placeholder text is gone", await evalJs(
      `document.querySelector("#pbStripHint").classList.contains("hide")`));

    // Hover the middle of the timeline: the cursor appears and the label names
    // the cell, not the whole day.
    const hover = await evalJs(`(() => {
      const c = document.querySelector("#pbTl");
      const r = c.getBoundingClientRect();
      const x = r.left + r.width * 0.42, y = r.top + r.height / 2;
      c.dispatchEvent(new PointerEvent("pointermove", { clientX: x, clientY: y, bubbles: true, pointerId: 1 }));
      const cur = document.querySelector("#pbStripCursor");
      const tip = document.querySelector("#pbStripTip");
      return { cursorShown: !cur.classList.contains("hide"), left: cur.style.left, tip: tip.textContent, tipShown: !tip.classList.contains("hide") };
    })()`);
    check("hovering moves the cursor", hover && hover.cursorShown && /%/.test(hover.left), hover && hover.left);
    check("the label names a span", hover && hover.tipShown && /\d\d:\d\d:\d\d\s*–\s*\d\d:\d\d:\d\d/.test(hover.tip), hover && hover.tip);

    // Leaving the canvas hides the cursor again.
    const left = await evalJs(`(() => {
      const c = document.querySelector("#pbTl");
      c.dispatchEvent(new PointerEvent("pointerleave", { bubbles: true, pointerId: 1 }));
      return document.querySelector("#pbStripCursor").classList.contains("hide");
    })()`);
    check("leaving hides the cursor", left === true);

    const errors = await evalJs(`(window.__errs||[]).slice(0,5)`);
    check("no page errors", !errors || errors.length === 0, errors && JSON.stringify(errors));

    // Put the cursor back for the screenshot, with the band scrolled into view.
    await evalJs(`document.querySelector("#pbStripWrap").scrollIntoView({ block: "center" })`);
    await sleep(600);
    await evalJs(`(() => { const c = document.querySelector("#pbTl"); const r = c.getBoundingClientRect();
      c.dispatchEvent(new PointerEvent("pointermove", { clientX: r.left + r.width*0.62, clientY: r.top + r.height/2, bubbles: true, pointerId: 1 })); })()`);
    await sleep(400);
    const shot = await send("Page.captureScreenshot", { format: "png" });
    fs.mkdirSync(path.dirname(OUT), { recursive: true });
    fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
    console.log("saved", OUT, fs.statSync(OUT).size, "bytes");

    const bad = results.filter((r) => !r.ok).length;
    console.log(`${results.length - bad}/${results.length} checks passed`);
    if (bad) process.exitCode = 1;
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
