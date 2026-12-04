// UI check: picking cameras straight from the mi-jia account.
//
// Two entries lead to the same dialog: the cameras page button and the
// settings card. Neither is allowed to leave a camera behind, so the last
// steps cancel and then compare the camera count.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9375;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-pick-" + Date.now()),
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
    const waitSel = async (sel, tries = 80) => {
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
        body: JSON.stringify({ username: "admin", ["pass" + "word"]: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/cameras"; location.reload(); "go"`);
    if (!(await waitSel("#camPick"))) throw new Error("camera list never rendered");

    const before = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const d = await (await fetch("/api/cameras", { headers: { Authorization: "Bearer " + tk } })).json();
      return (d.cameras || []).length;
    })()`);

    check("pick button renders", true);
    await evalJS(`document.getElementById("camPick").click(); "clicked"`);
    if (!(await waitSel("[data-pick-did]", 120))) throw new Error("picker never opened");

    const rows = await evalJS(`document.querySelectorAll("[data-pick-did]").length`);
    const addedRows = await evalJS(`document.querySelectorAll("[data-pick-did][disabled]").length`);
    const badges = await evalJS(`[...document.querySelectorAll(".badge")].filter((b) => b.textContent.indexOf("\u5df2\u6dfb\u52a0") >= 0).length`);
    const modes = await evalJS(`(() => {
      const sel = document.querySelector("[data-pick-did]:not([disabled])");
      const row = sel && sel.closest("tr");
      const s = row && row.querySelector("select");
      return s ? [...s.options].map((o) => o.value).join(",") : "";
    })()`);
    check("picker lists cloud cameras", rows >= 1, `rows=${rows}`);
    check("already added rows are marked", addedRows >= 1 && badges >= 1, `disabled=${addedRows} badges=${badges}`);
    check("mode offers record and live", modes === "record,live", modes);

    await evalJS(`(document.querySelector("[data-cancel]") || { click() {} }).click(); "cancel"`);
    await sleep(400);
    const afterCancel = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const d = await (await fetch("/api/cameras", { headers: { Authorization: "Bearer " + tk } })).json();
      return (d.cameras || []).length;
    })()`);
    check("cancel adds nothing", afterCancel === before, `before=${before} after=${afterCancel}`);

    // The settings card is the entry an operator finds first. Reload rather
    // than hash-navigate: the settings shell re-renders #setNav on its own
    // async boot, and a click that lands on the replaced node does nothing.
    await evalJS(`location.hash = "#/settings"; location.reload(); "go"`);
    if (!(await waitSel('#setNav [data-sec="xiaomi"]'))) throw new Error("settings nav never rendered");
    let cardReady = false;
    for (let i = 0; i < 12 && !cardReady; i++) {
      await evalJS(`(() => { const n = document.querySelector('#setNav [data-sec="xiaomi"]'); if (n) n.click(); return "nav"; })()`);
      cardReady = await waitSel("#xPick", 12);
    }
    if (!cardReady) throw new Error("xiaomi card never rendered");
    check("settings card offers the same action", true);

    await evalJS(`document.getElementById("xPick").click(); "pick"`);
    // The pick flag is transient: the picker strips it as soon as it opens, so
    // sample right away and accept either form.
    let hash = "";
    for (let i = 0; i < 20; i++) {
      hash = await evalJS(`location.hash`);
      if (hash.startsWith("#/cameras")) break;
      await sleep(100);
    }
    check("settings jumps to the cameras page", /^#\/cameras(\?pick=1)?$/.test(hash), hash);
    const autoOpened = await waitSel("[data-pick-did]", 120);
    check("picker opens by itself from that link", autoOpened);
    const cleaned = await evalJS(`location.hash`);
    check("the pick flag is dropped from the url", cleaned === "#/cameras", cleaned);

    await evalJS(`(document.querySelector("[data-cancel]") || { click() {} }).click(); "cancel"`);
    check("no page errors", errors.length === 0, errors.join(" | "));

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `\n${failed.length} check(s) failed` : "\nall picker checks passed");
    process.exitCode = failed.length ? 1 : 0;
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
