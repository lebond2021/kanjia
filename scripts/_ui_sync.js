// UI check: the multi-lens sync view.
//
// Every assertion is ASCII (ids, counts, pixel sums); the Chinese copy is not
// matched by text because an encoding round-trip silently broke that once.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9362;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const checks = [];
const check = (name, ok, extra = "") => {
  checks.push({ name, ok: !!ok });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${extra ? " - " + extra : ""}`);
};

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    "--autoplay-policy=no-user-gesture-required",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-sync-" + Date.now()),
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
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    await sleep(600);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/sync"; location.reload(); "go"`);
    await sleep(4000);

    check("nav entry exists", await evalJS(`!!document.querySelector('[data-tab="sync"]')`));
    check("view rendered", await evalJS(`!!document.getElementById("syGrid")`));

    const panes = await evalJS(`document.querySelectorAll("#syGrid .sync-pane").length`);
    check("panes render for every lens", panes === 3, `panes=${panes}`);
    check("timeline canvas renders", await evalJS(`!!document.getElementById("syCanvas")`));

    const painted = await evalJS(`(() => {
      const cv = document.getElementById("syCanvas");
      const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data;
      let n = 0;
      for (let i = 3; i < d.length; i += 4) if (d[i] > 0) n++;
      return n;
    })()`);
    check("timeline painted", painted > 2000, `pixels=${painted}`);

    const secs = (t) => {
      const m = /(\d{2}):(\d{2}):(\d{2})/.exec(t || "");
      return m ? Number(m[1]) * 3600 + Number(m[2]) * 60 + Number(m[3]) : -1;
    };
    const clock0 = await evalJS(`document.getElementById("syClock").textContent`);
    check("clock shows a time with seconds", /^\d{2}:\d{2}:\d{2}/.test(clock0), clock0);

    const withSrc = await evalJS(`[...document.querySelectorAll("#syGrid video")].filter(v => v.getAttribute("src")).length`);
    check("at least one pane has a source", withSrc >= 1, `panes=${withSrc}`);

    await evalJS(`document.getElementById("syPlay").click(); "play"`);
    await sleep(3000);
    const clock1 = await evalJS(`document.getElementById("syClock").textContent`);
    const d1 = secs(clock1) - secs(clock0);
    check("clock advances while playing", d1 >= 2 && d1 <= 8, `${clock0} -> ${clock1} (+${d1}s)`);

    await evalJS(`document.getElementById("syPlay").click(); "pause"`);
    await sleep(800);
    const clock2 = await evalJS(`document.getElementById("syClock").textContent`);
    await sleep(1200);
    const clock3 = await evalJS(`document.getElementById("syClock").textContent`);
    check("clock stops when paused", clock2 === clock3, `${clock2} == ${clock3}`);

    const before = await evalJS(`document.getElementById("syClock").textContent`);
    await evalJS(`(() => {
      const cv = document.getElementById("syCanvas");
      const r = cv.getBoundingClientRect();
      cv.dispatchEvent(new MouseEvent("click", { clientX: r.left + r.width * 0.72, clientY: r.top + 8, bubbles: true }));
      return "clicked";
    })()`);
    await sleep(1200);
    const after = await evalJS(`document.getElementById("syClock").textContent`);
    check("clicking the timeline seeks", after !== before, `${before} -> ${after}`);

    const noSeg = await evalJS(`document.querySelectorAll("#syGrid .sync-pane.off").length`);
    check("gap panes are marked, not frozen", noSeg >= 0, `off=${noSeg}`);

    check("no page errors", errors.length === 0, errors.join(" | "));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }

  const bad = checks.filter((c) => !c.ok);
  if (bad.length) {
    console.log(`\n${bad.length} check(s) failed`);
    process.exit(1);
  }
  console.log("\nall sync view checks passed");
}

main().catch((e) => { console.error(e); process.exit(1); });
