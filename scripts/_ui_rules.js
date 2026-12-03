// UI check: region rules editor (interest area / dwell / line crossing).
//
// Assertions stay ASCII: element ids, row counts, API counts. Chinese strings
// in this file have been mangled by editor round-trips before, so none are used.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9358;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const checks = [];
const check = (name, ok, extra = "") => {
  checks.push({ name, ok: !!ok });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${extra ? " - " + extra : ""}`);
};

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-rules-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("no CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const errors = [];
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) {
        const { res, rej } = pending.get(m.id);
        pending.delete(m.id);
        m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result);
        return;
      }
      if (m.method === "Runtime.exceptionThrown") {
        errors.push((m.params.exceptionDetails || {}).text || "exception");
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params }));
    });
    const evalJS = async (expression) => {
      const out = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text + " " + JSON.stringify(out.exceptionDetails.exception || {}));
      return out.result && out.result.value;
    };

    // The settings view paints its nav immediately, but boot has to finish the
    // auth check first. Poll instead of guessing a sleep: a cold Chrome plus a
    // busy server can take a few seconds.
    const waitSel = async (sel, tries = 60) => {
      for (let i = 0; i < tries; i++) {
        if (await evalJS(`!!document.querySelector(${JSON.stringify(sel)})`)) return true;
        await sleep(250);
      }
      return false;
    };


    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    await sleep(600);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/settings"; location.reload(); "go"`);
    await waitSel('#setNav [data-sec="motion"]');
    await evalJS(`document.querySelector('#setNav [data-sec="motion"]').click(); "clicked"`);
    await sleep(1500);

    check("rules card renders", await evalJS(`!!document.getElementById("rStage")`));
    check("rules canvas renders", await evalJS(`!!document.getElementById("rCanvas")`));
    check("rules table renders", await evalJS(`!!document.getElementById("rBody")`));

    // Snapshot every lens's rules first: this script paints and clears them.
    const snapshot = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const cams = await (await fetch("/api/cameras", { headers: { Authorization: "Bearer " + tk } })).json();
      const out = {};
      for (const c of cams.cameras || []) for (const l of c.lenses || []) {
        const r = await (await fetch("/api/lenses/" + encodeURIComponent(l.id) + "/rules", { headers: { Authorization: "Bearer " + tk } })).json();
        out[l.id] = r.rules || [];
      }
      return out;
    })()`);
    check("rules snapshotted", snapshot && Object.keys(snapshot).length > 0, `lenses=${Object.keys(snapshot || {}).length}`);

    const lens = await evalJS(`document.getElementById("rLens").value`);
    const clearRes = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const r = await fetch("/api/lenses/" + encodeURIComponent(${JSON.stringify(lens)}) + "/rules", {
        method: "PUT", headers: { "Content-Type": "application/json", Authorization: "Bearer " + tk },
        body: JSON.stringify({ rules: [] }) });
      return r.status;
    })()`);
    check("rules cleared for a clean start", clearRes === 200, `status=${clearRes}`);
    await evalJS(`location.reload(); "reload"`);
    await sleep(3000);
    await waitSel('#setNav [data-sec="motion"]');
    await evalJS(`document.querySelector('#setNav [data-sec="motion"]').click(); "back"`);
    await sleep(1800);

    let w = 0;
    for (let i = 0; i < 40; i++) {
      w = await evalJS(`(() => { const i = document.getElementById("rImg"); return i ? i.naturalWidth : 0; })()`);
      if (w > 0) break;
      await sleep(250);
    }
    check("live frame loaded", w > 0, `width=${w}`);

    check("include mode is the default",
      await evalJS(`document.getElementById("rModeInc").classList.contains("primary")`));

    // Drag a rectangle in include mode.
    const afterRect = await evalJS(`(() => {
      const cv = document.getElementById("rCanvas");
      const r = cv.getBoundingClientRect();
      const at = (fx, fy) => ({ clientX: r.left + fx * r.width, clientY: r.top + fy * r.height });
      const fire = (t, p) => cv.dispatchEvent(new PointerEvent(t, { ...p, bubbles: true, pointerId: 1, isPrimary: true }));
      fire("pointerdown", at(0.20, 0.25));
      fire("pointermove", at(0.55, 0.60));
      fire("pointerup", at(0.55, 0.60));
      return document.querySelectorAll("#rBody [data-rdel]").length;
    })()`);
    check("dragging adds an interest area", afterRect === 1, `rows=${afterRect}`);

    // Two clicks in line mode.
    const afterLine = await evalJS(`(() => {
      document.getElementById("rModeLine").click();
      const cv = document.getElementById("rCanvas");
      const r = cv.getBoundingClientRect();
      const at = (fx, fy) => ({ clientX: r.left + fx * r.width, clientY: r.top + fy * r.height });
      const fire = (t, p) => cv.dispatchEvent(new PointerEvent(t, { ...p, bubbles: true, pointerId: 1, isPrimary: true }));
      fire("pointerdown", at(0.10, 0.80));
      fire("pointerup", at(0.10, 0.80));
      fire("pointerdown", at(0.90, 0.80));
      fire("pointerup", at(0.90, 0.80));
      return document.querySelectorAll("#rBody [data-rdel]").length;
    })()`);
    check("two clicks add a line", afterLine === 2, `rows=${afterLine}`);

    const saved = await evalJS(`(async () => {
      document.getElementById("rSave").click();
      await new Promise((r) => setTimeout(r, 1200));
      const tk = localStorage.getItem("kanjia_token") || "";
      const d = await (await fetch("/api/lenses/" + encodeURIComponent(${JSON.stringify(lens)}) + "/rules", { headers: { Authorization: "Bearer " + tk } })).json();
      return { count: d.count, kinds: (d.rules || []).map((x) => x.kind).join(",") };
    })()`);
    check("save reaches the API", saved && saved.count === 2, JSON.stringify(saved));
    check("both kinds stored", saved && saved.kinds === "include,line", saved && saved.kinds);

    // Undo both, save, and confirm the API agrees.
    const cleared = await evalJS(`(async () => {
      document.getElementById("rUndo").click();
      document.getElementById("rUndo").click();
      const rows = document.querySelectorAll("#rBody [data-rdel]").length;
      document.getElementById("rSave").click();
      await new Promise((r) => setTimeout(r, 1200));
      const tk = localStorage.getItem("kanjia_token") || "";
      const d = await (await fetch("/api/lenses/" + encodeURIComponent(${JSON.stringify(lens)}) + "/rules", { headers: { Authorization: "Bearer " + tk } })).json();
      return { rows, count: d.count };
    })()`);
    check("undo empties the table", cleared && cleared.rows === 0, `rows=${cleared && cleared.rows}`);
    check("clearing saves too", cleared && cleared.count === 0, `count=${cleared && cleared.count}`);

    // Restore the operator's configuration.
    const restored = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const snap = ${JSON.stringify(snapshot)};
      let n = 0;
      for (const [lid, rules] of Object.entries(snap)) {
        const r = await fetch("/api/lenses/" + encodeURIComponent(lid) + "/rules", {
          method: "PUT", headers: { "Content-Type": "application/json", Authorization: "Bearer " + tk },
          body: JSON.stringify({ rules }) });
        if (r.ok) n++;
      }
      return { restored: n, total: Object.keys(snap).length };
    })()`);
    check("rules restored", restored && restored.restored === restored.total,
      `${restored && restored.restored}/${restored && restored.total}`);

    check("no page errors", errors.length === 0, `${errors.length}`);

    const failed = checks.filter((c) => !c.ok);
    if (failed.length) { console.log("FAILED: " + failed.map((c) => c.name).join(", ")); process.exitCode = 1; }
    else console.log(`all ${checks.length} rules UI checks passed`);
  } finally {
    if (ws) try { ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error("error:", e.message); process.exitCode = 1; });
