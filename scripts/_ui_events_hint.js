// UI check: the events page explains itself when a lens has detection switched off.
// A lens with detect=false produces no events at all; without this banner the
// empty list looks like a broken feature.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9347;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-hint-" + Date.now()),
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
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text);
      return out.result && out.result.value;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await sleep(600);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);

    const lens = await evalJS(`(async () => {
      const h = { Authorization: "Bearer " + localStorage.getItem("kanjia_token") };
      const d = await (await fetch("/api/cameras", { headers: h })).json();
      for (const c of d.cameras || []) for (const l of c.lenses || []) if (l.enabled) return l.id;
      return "";
    })()`);
    check("found an enabled lens", !!lens, lens);

    const setDetect = async (on) => evalJS(`(async () => {
      const h = { Authorization: "Bearer " + localStorage.getItem("kanjia_token"), "Content-Type": "application/json" };
      const r = await fetch("/api/lenses/" + encodeURIComponent(${JSON.stringify(lens)}),
        { method: "PATCH", headers: h, body: JSON.stringify({ detect: ${on} }) });
      const d = await r.json();
      return { status: r.status, detect: d.detect };
    })()`);

    const go = async () => {
      await evalJS(`location.hash = "#/events"; location.reload(); "go"`);
      await sleep(2600);
    };
    const banner = () => evalJS(`(() => {
      const b = document.querySelector(".banner.warn");
      return b ? { href: b.getAttribute("href"), len: b.textContent.trim().length } : null;
    })()`);

    const off = await setDetect(false);
    check("detection switched off for the probe", off && off.status === 200 && off.detect === false, JSON.stringify(off));
    await go();
    const shown = await banner();
    check("banner appears when a lens has detection off", !!shown, shown ? `href=${shown.href}` : "missing");
    check("banner links to the cameras page", !!shown && shown.href === "#/cameras");

    const on = await setDetect(true);
    check("detection restored", on && on.status === 200 && on.detect === true, JSON.stringify(on));
    await go();
    const hidden = await banner();
    check("banner gone once detection is back on", hidden === null, hidden ? `still: ${hidden.href}` : "");

    check("no page errors", errors.length === 0, errors.slice(0, 3).join(" | "));

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `${failed.length} check(s) failed` : "all events hint checks passed");
    process.exitCode = failed.length ? 1 : 0;
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
