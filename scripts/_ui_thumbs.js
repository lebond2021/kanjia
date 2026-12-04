// UI check: the event grid keeps a 16:9 picture box and says "no snapshot"
// when a thumbnail is missing, instead of showing a grey rectangle.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9374;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-thumbs-" + Date.now()),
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
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    await sleep(500);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/events"; location.reload(); "go"`);
    await sleep(3500);

    let cards = 0;
    for (let i = 0; i < 40; i++) {
      cards = await evalJS(`document.querySelectorAll("#evGrid .ev-card").length`);
      if (cards > 0) break;
      await sleep(250);
    }
    check("cards render", cards > 0, "cards=" + cards);
    check("every card has a picture box",
      (await evalJS(`[...document.querySelectorAll("#evGrid .ev-card")].every(c => c.querySelector(".ev-shot"))`)));
    check("the picture box holds an img",
      (await evalJS(`[...document.querySelectorAll("#evGrid .ev-shot")].every(s => s.querySelector("img"))`)));
    // Events whose thumbnail was cleared (old grey frames, deleted files) show
    // the placeholder on purpose, so a handful of missing boxes is expected; a
    // page full of them is not.
    const missing = await evalJS(`[...document.querySelectorAll("#evGrid .ev-shot.missing")].length`);
    check("only a few cards fall back to the placeholder", missing <= 20, "missing=" + missing);

    // Point one card at an event that has no thumbnail and watch the fallback.
    // The cards carry a srcset now, and srcset wins over src: without clearing
    // it the browser keeps the 480w candidate and never sees the 404.
    const fallback = await evalJS(`(async () => {
      const shot = document.querySelector("#evGrid .ev-shot");
      const img = shot.querySelector("img");
      img.removeAttribute("srcset");
      img.removeAttribute("sizes");
      img.src = "/api/events/999999/thumb";
      for (let i = 0; i < 40 && !shot.classList.contains("missing"); i++) await new Promise(r => setTimeout(r, 100));
      const ph = shot.querySelector(".ev-shot-ph");
      return { missing: shot.classList.contains("missing"), text: (ph.textContent || "").trim(),
               visible: getComputedStyle(ph).display !== "none", imgHidden: getComputedStyle(img).display === "none" };
    })()`);
    check("a 404 thumbnail marks the box", fallback.missing);
    check("the fallback text is shown", fallback.visible && fallback.text.length > 0, JSON.stringify(fallback.text));
    check("the broken image is hidden", fallback.imgHidden);

    // The cleaned-up events must answer 404 so the browser can fall back.
    const cleaned = await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const ids = [2277, 2308, 2334, 2346, 2360, 2361, 2402, 2482, 2851, 2873, 2882];
      const out = [];
      for (const eid of ids) {
        const r = await fetch("/api/events/" + eid + "/thumb", { headers: { Authorization: "Bearer " + t } });
        out.push(r.status);
      }
      return out;
    })()`);
    check("cleaned events have no thumbnail", cleaned.every((s) => s === 404), JSON.stringify(cleaned));

    check("no page errors", errors.length === 0, errors.slice(0, 2).join(" | "));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().then(() => {
  const bad = checks.filter((c) => !c.ok).length;
  console.log(bad === 0 ? "all thumbnail checks passed" : bad + " check(s) failed");
  process.exit(bad === 0 ? 0 : 1);
}).catch((e) => { console.error(e.message); process.exit(1); });
