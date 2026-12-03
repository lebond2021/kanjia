// UI check: the events wall must make the date visible.
// Before this, every card showed only "08:15", so a 30 day range read as one
// continuous day. Now cards on older days carry "MM-DD HH:MM" and the grid gets
// a separator whenever the calendar day changes.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9350;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-evdate-" + Date.now()),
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

    const go = async (range) => {
      await evalJS(`location.hash = "#/events"; location.reload(); "go"`);
      await sleep(3200);
      const ok = await evalJS(`(() => {
        const sel = document.querySelector("#evRange");
        if (!sel) return false;
        sel.value = ${JSON.stringify(range)};
        sel.dispatchEvent(new Event("change", { bubbles: true }));
        return sel.value;
      })()`);
      await sleep(2600);
      return ok;
    };

    // Walk the grid in DOM order: separators set the current day, so each card
    // can be attributed to the day header it sits under.
    const walk = () => evalJS(`(() => {
      const grid = document.querySelector("#evGrid");
      if (!grid) return null;
      const out = { days: [], cards: [] };
      let day = null;
      for (const n of grid.children) {
        if (n.classList.contains("ev-day")) {
          day = n.textContent.trim();
          out.days.push(day);
          continue;
        }
        if (!n.classList.contains("ev-card")) continue;
        const meta = n.querySelector(".meta");
        const spans = meta ? meta.querySelectorAll("span") : [];
        const label = spans.length ? spans[spans.length - 1].textContent.trim() : "";
        out.cards.push({ day, label });
      }
      return out;
    })()`);

    await go("7d");
    const week = await walk();
    check("event grid renders", !!week && week.cards.length > 0, week ? week.cards.length + " cards" : "no grid");
    check("day separators render", !!week && week.days.length >= 2, week ? week.days.join(" | ") : "");
    check("separator text is short and readable",
      !!week && week.days.every((d) => d.length > 0 && d.length <= 40), week ? week.days[0] : "");

    const older = (week ? week.cards : []).filter((c) => c.day && c.day !== "今天");
    check("cards from earlier days carry a date",
      older.length > 0 && older.every((c) => /^\d{2}-\d{2} \d{2}:\d{2}/.test(c.label)),
      older.length ? older[0].label : "no earlier-day cards in range");

    const todays = (week ? week.cards : []).filter((c) => c.day === "今天");
    check("today cards stay clock-only", todays.every((c) => /^\d{2}:\d{2}/.test(c.label)),
      todays.length ? todays[0].label : "no card from today");

    const grouped = (week ? week.cards : []).filter((c) => c.label.includes(" \u2013 "));
    const ascending = (label) => {
      const m = label.match(/(\d{2}):(\d{2}) \u2013 (\d{2}):(\d{2})$/);
      if (!m) return false;
      return (+m[1]) * 60 + (+m[2]) <= (+m[3]) * 60 + (+m[4]);
    };
    check("grouped runs read start to end",
      grouped.length > 0 && ascending(grouped[0].label),
      grouped.length ? grouped[0].label : "none in view");

    await go("30d");
    const month = await walk();
    check("30 day range gets more separators", !!month && month.days.length >= (week ? week.days.length : 2),
      month ? month.days.length + " days" : "no grid");
    check("still no page errors", errors.length === 0, errors.slice(0, 3).join(" | "));

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `${failed.length} check(s) failed` : "all event date checks passed");
    process.exitCode = failed.length ? 1 : 0;
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
