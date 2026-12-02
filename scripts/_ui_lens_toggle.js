// Acceptance: the per-lens 录像 / 检测 switches on the cameras page must stick.
// Those PATCH URLs carry a lens id containing "#", so they have to be encoded;
// unencoded they hit /api/lenses/<cam> and 404, and the checkbox snaps back.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9343;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-lens-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  const fails = [];
  const ok = (name, cond, detail) => {
    console.log((cond ? "ok   " : "FAIL ") + name + (detail === undefined ? "" : "  " + JSON.stringify(detail)));
    if (!cond) fails.push(name);
  };

  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");
    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const problems = [];
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
        return;
      }
      if (msg.method === "Runtime.exceptionThrown") {
        const d = msg.params.exceptionDetails;
        problems.push("exception: " + ((d.exception && (d.exception.description || d.exception.value)) || d.text));
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params }));
    });
    const evalJS = async (expression) => {
      const out = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text);
      return out.result.value;
    };
    const until = async (expr, tries = 80) => {
      for (let i = 0; i < tries; i++) {
        try {
          const v = await evalJS(expr);
          if (v) return v;
        } catch (_) {}
        await sleep(250);
      }
      return null;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(1500);

    await evalJS(`(() => {
      document.getElementById("loginUser").value = "admin";
      document.getElementById("loginPass").value = ${JSON.stringify(PASS)};
      document.getElementById("loginForm").dispatchEvent(new Event("submit", { cancelable: true, bubbles: true }));
      return "submit";
    })()`);
    const ready = await until(`document.querySelector("#view .page-head") ? 1 : 0`, 80);
    ok("login + shell", !!ready);

    await send("Page.navigate", { url: APP + "#/cameras" });
    await sleep(2200);
    const loaded = await until(`document.querySelector("[data-lens-record]") ? 1 : 0`, 80);
    ok("cameras page shows lens switches", !!loaded);

    const lensID = await evalJS(`document.querySelector("[data-lens-record]").dataset.lensRecord`);
    const flag = async (key) => {
      const out = await evalJS(`(async () => {
        const t = localStorage.getItem("kanjia_token");
        const r = await fetch("/api/cameras", { headers: { Authorization: "Bearer " + t } });
        const d = await r.json();
        for (const c of d.cameras || []) {
          for (const l of c.lenses || []) {
            if (l.id === ${JSON.stringify(lensID)}) return !!l.${key};
          }
        }
        return null;
      })()`);
      return out;
    };
    ok("lens id carries #", /#/.test(lensID), lensID);

    // ---- 录像 off ----
    const recBefore = await flag("record");
    await evalJS(`(() => { const n = document.querySelector("[data-lens-record]"); n.click(); return n.checked; })()`);
    const recOff = await until(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/cameras", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      for (const c of d.cameras || []) for (const l of c.lenses || []) if (l.id === ${JSON.stringify(lensID)}) return l.record === false;
      return false;
    })()`, 40);
    ok("record switch turns off", !!recOff, { before: recBefore });

    // The view reloads on hash re-entry; the checkbox must reflect the stored value.
    await send("Page.navigate", { url: APP + "#/events" });
    await sleep(400);
    await send("Page.navigate", { url: APP + "#/cameras" });
    const recStays = await until(`(() => {
      const n = document.querySelector("[data-lens-record]");
      return n && !n.checked ? 1 : 0;
    })()`, 60);
    ok("record stays off after reload", !!recStays);

    // ---- 检测 off ----
    await evalJS(`(() => { document.querySelector("[data-lens-detect]").click(); return 1; })()`);
    const detOff = await until(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/cameras", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      for (const c of d.cameras || []) for (const l of c.lenses || []) if (l.id === ${JSON.stringify(lensID)}) return l.detect === false;
      return false;
    })()`, 60);
    ok("detect switch turns off", !!detOff);

    // ---- restore both ----
    await send("Page.navigate", { url: APP + "#/settings" });
    await sleep(300);
    await send("Page.navigate", { url: APP + "#/cameras" });
    await until(`document.querySelector("[data-lens-record]") ? 1 : 0`, 60);
    await evalJS(`(() => {
      const r = document.querySelector("[data-lens-record]");
      const d = document.querySelector("[data-lens-detect]");
      if (!r.checked) r.click();
      if (!d.checked) d.click();
      return 1;
    })()`);
    const back = await until(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/cameras", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      for (const c of d.cameras || []) for (const l of c.lenses || []) if (l.id === ${JSON.stringify(lensID)}) return l.record && l.detect;
      return false;
    })()`, 60);
    ok("switches restored", !!back);

    ok("no page errors", problems.length === 0, problems);
  } finally {
    try { ws && ws.close(); } catch {}
    chrome.kill();
  }
  if (fails.length) {
    console.log("\nfailures:", fails.join(", "));
    process.exit(1);
  }
  console.log("\nall lens toggle checks passed");
}

main().catch((e) => { console.error(e); process.exit(1); });
