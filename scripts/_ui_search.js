// UI check: events page search box, clip chip and result counter.
//
// Assertions are ASCII: element ids, numbers and class names only. Chinese copy
// is checked by shape (a count string that contains "/" means "page / total").
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9361;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-search-" + Date.now()),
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
    await evalJS(`location.hash = "#/events"; location.reload(); "go"`);
    await sleep(3200);

    const cards = () => evalJS(`document.querySelectorAll("#evGrid .ev-card").length`);
    const countText = () => evalJS(`(document.getElementById("evCount") || {}).textContent || ""`);

    check("search box renders", await evalJS(`!!document.getElementById("evQ")`));
    check("clip chip renders", await evalJS(`!!document.getElementById("evClip")`));
    check("person chip starts hidden", await evalJS(`document.getElementById("evPersonChip").classList.contains("hide")`));

    let n0 = 0;
    for (let i = 0; i < 30; i++) {
      n0 = await cards();
      if (n0 > 0) break;
      await sleep(250);
    }
    check("events listed", n0 > 0, `cards=${n0}`);
    const c0 = await countText();
    check("counter shows a total", /^(\d+ 条|\d+ \/ \d+ 条)$/.test(c0), c0);

    // Type a lens name that certainly matches, through the same input event the
    // browser would fire, then let the 300 ms debounce run.
    await evalJS(`(() => { const el = document.getElementById("evQ"); el.value = "indoor"; el.dispatchEvent(new Event("input")); return "typed"; })()`);
    await sleep(1500);
    const c1 = await countText();
    const n1 = await cards();
    check("search narrows the list", /\/\s*\d+ 条$/.test(c1), c1);
    check("search keeps matching cards", n1 > 0, `cards=${n1}`);

    await evalJS(`document.getElementById("evClip").click(); "clicked"`);
    await sleep(1200);
    const clipOn = await evalJS(`document.getElementById("evClip").classList.contains("on")`);
    const c2 = await countText();
    check("clip chip turns on", clipOn === true);
    check("clip filter changes the count", c2 !== c1, `${c1} -> ${c2}`);

    await evalJS(`document.getElementById("evClip").click(); "off"`);
    await sleep(900);
    check("clip chip turns off", (await evalJS(`document.getElementById("evClip").classList.contains("on")`)) === false);

    await evalJS(`(() => { const el = document.getElementById("evQ"); el.value = "zzzz-no-such-thing"; el.dispatchEvent(new Event("input")); return "typed"; })()`);
    await sleep(1500);
    const c3 = await countText();
    check("unknown search reports zero", /^0 条$/.test(c3), c3);
    check("empty state replaces the grid", (await evalJS(`document.querySelectorAll("#evGrid .ev-card").length`)) === 0);

    await evalJS(`(() => { const el = document.getElementById("evQ"); el.value = ""; el.dispatchEvent(new Event("input")); return "cleared"; })()`);
    await sleep(1500);
    check("clearing restores the list", (await cards()) > 0, await countText());

    // A phrase is parsed into filters, and the page shows what it understood.
    await evalJS(`(() => { const el = document.getElementById("evQ"); el.value = "\u8f66 \u4eca\u5929"; el.dispatchEvent(new Event("input")); return "typed"; })()`);
    await sleep(1700);
    const chips = (await evalJS(`(document.getElementById("evParsed").textContent || "").trim()`)).replace(/\s+/g, " ");
    check("phrase shows what it understood", chips.indexOf("\u8f66") >= 0, `chips=${chips}`);
    check("parsed row is visible", (await evalJS(`document.getElementById("evParsed").classList.contains("hide")`)) === false);
    const c4 = await countText();
    check("phrase keeps a real count", /^(\d+ \u6761|\d+ \/ \d+ \u6761)$/.test(c4), c4);

    await evalJS(`(() => { const el = document.getElementById("evQ"); el.value = "\u6709\u5207\u7247"; el.dispatchEvent(new Event("input")); return "typed"; })()`);
    await sleep(1700);
    const clipChips = (await evalJS(`(document.getElementById("evParsed").textContent || "").trim()`)).replace(/\s+/g, " ");
    check("clip word becomes a chip", clipChips.indexOf("\u5207\u7247") >= 0, clipChips);

    await evalJS(`(() => { const el = document.getElementById("evQ"); el.value = ""; el.dispatchEvent(new Event("input")); return "cleared"; })()`);
    await sleep(1500);
    check("parsed row hides again", (await evalJS(`document.getElementById("evParsed").classList.contains("hide")`)) === true);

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
  console.log("\nall events search checks passed");
}

main().catch((e) => { console.error(e); process.exit(1); });
