// UI check: phone shell + PWA plumbing (no assertions on Chinese text).
//
// Runs a 390x844 mobile viewport: the tab strip must sit at the bottom, the
// manifest must be served with icons, and the service worker registration must
// fail quietly on plain http (it only runs in a secure context).
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9364;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-mobile-" + Date.now()),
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

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await send("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 5 });
    await sleep(600);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/events"; location.reload(); "go"`);
    await sleep(3000);

    const manifest = await evalJS(`(async () => {
      const link = document.querySelector('link[rel="manifest"]');
      if (!link) return { ok: false };
      const res = await fetch(link.getAttribute("href"));
      const body = res.ok ? await res.json() : null;
      return { ok: res.ok, status: res.status, icons: body ? (body.icons || []).length : 0,
        display: body ? body.display : "", start: body ? body.start_url : "" };
    })()`);
    check("manifest is linked and served", manifest.ok && manifest.status === 200, `status=${manifest.status}`);
    check("manifest declares icons", manifest.icons >= 2, `icons=${manifest.icons}`);
    check("manifest is standalone", manifest.display === "standalone", manifest.display || "");
    check("manifest starts at the root", manifest.start === "/", manifest.start || "");

    const icons = await evalJS(`(async () => {
      const out = [];
      for (const p of ["/icon-192.png", "/icon-512.png", "/apple-touch-icon.png"]) {
        const r = await fetch(p, { method: "HEAD" });
        out.push(p + ":" + r.status);
      }
      return out.join(" ");
    })()`);
    check("icon files are served", !/:(?!200)/.test(icons), icons);

    const shell = await evalJS(`(async () => {
      const r = await fetch("/offline.html", { method: "HEAD" });
      const sw = await fetch("/sw.js");
      const text = sw.ok ? await sw.text() : "";
      return { offline: r.status, sw: sw.status, skipsApi: text.includes("/api/") };
    })()`);
    check("offline page is served", shell.offline === 200, `status=${shell.offline}`);
    check("service worker script is served", shell.sw === 200, `status=${shell.sw}`);
    check("service worker leaves the API alone", shell.skipsApi);

    const nav = await evalJS(`(() => {
      const tabs = document.getElementById("nav");
      const cs = getComputedStyle(tabs);
      const r = tabs.getBoundingClientRect();
      return { links: tabs.querySelectorAll("a").length, pos: cs.position,
        bottom: Math.round(window.innerHeight - r.bottom), width: Math.round(r.width),
        icons: [...tabs.querySelectorAll("a .ic")].filter((el) => getComputedStyle(el).display !== "none").length };
    })()`);
    check("every tab is present", nav.links === 7, `links=${nav.links}`);
    check("tab strip is pinned to the bottom", nav.pos === "fixed" && Math.abs(nav.bottom) <= 2, `${nav.pos} bottom=${nav.bottom}`);
    check("tab strip spans the viewport", nav.width >= 380, `width=${nav.width}`);
    check("tabs keep their icons on a phone", nav.icons === 7, `icons=${nav.icons}`);

    const layout = await evalJS(`(() => {
      const view = document.getElementById("view");
      const pad = parseFloat(getComputedStyle(view).paddingBottom);
      const grid = document.querySelector(".ev-grid");
      const cols = grid ? getComputedStyle(grid).gridTemplateColumns.split(" ").length : 0;
      const card = document.querySelector(".ev-card");
      return { pad, cols, cards: document.querySelectorAll(".ev-card").length,
        cardW: card ? Math.round(card.getBoundingClientRect().width) : 0 };
    })()`);
    check("content clears the bottom bar", layout.pad >= 72, `padding=${layout.pad}`);
    check("event grid stays two columns", layout.cols === 2, `cols=${layout.cols}`);
    check("event cards render", layout.cards > 0, `cards=${layout.cards} width=${layout.cardW}`);

    const swState = await evalJS(`(async () => {
      if (!("serviceWorker" in navigator)) return "unsupported";
      try { await navigator.serviceWorker.register("/sw.js?v=test"); return "registered"; }
      catch (e) { return "blocked:" + (e && e.name || "error"); }
    })()`);
    check("service worker registration is attempted safely", swState === "blocked:SecurityError" || swState === "registered" || swState === "unsupported", swState);

    check("no page errors", errors.length === 0, `errors=${errors.length}` + (errors.length ? " " + errors[0] : ""));

    const shot = await send("Page.captureScreenshot", { format: "png" });
    const out = path.join("runs", "mobile", "events-phone.png");
    fs.mkdirSync(path.dirname(out), { recursive: true });
    fs.writeFileSync(out, Buffer.from(shot.data, "base64"));
    console.log("saved " + out + " " + fs.statSync(out).size + " bytes");

    const failed = checks.filter((c) => !c.ok);
    if (failed.length) {
      console.log(`\n${failed.length} check(s) failed`);
      process.exitCode = 1;
    } else {
      console.log("\nall mobile checks passed");
    }
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
