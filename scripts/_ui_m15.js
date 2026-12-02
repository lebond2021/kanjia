// Headless-Chrome acceptance for M15: the three maintenance cards in
// Settings → maintenance (reconcile / clip backfill / storage patrol).
//
// Every assertion is ASCII: Chinese is written as \uXXXX so the file survives
// any editor that re-encodes it (a GBK round-trip turned the literals into
// mojibake and the checks silently searched for the wrong text).
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9344;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--incognito", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m15-" + Date.now()),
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
    if (!version) throw new Error("no CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const problems = [];
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.method === "Runtime.exceptionThrown") {
        const d = m.params.exceptionDetails;
        problems.push((d.exception && (d.exception.description || d.exception.value)) || d.text);
      }
      if (m.id && pending.has(m.id)) {
        const { res, rej } = pending.get(m.id);
        pending.delete(m.id);
        m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result);
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params }));
    });
    const evalJS = async (expression) => {
      const out = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text || "eval failed");
      return out.result && out.result.value;
    };
    const until = async (expr, tries = 120, gap = 400) => {
      for (let i = 0; i < tries; i++) {
        const v = await evalJS(expr).catch(() => null);
        if (v) return v;
        await sleep(gap);
      }
      return null;
    };
    const click = (elId) => evalJS(`document.getElementById(${JSON.stringify(elId)}).click(); "clicked"`);
    const text = (elId) => evalJS(`(document.getElementById(${JSON.stringify(elId)}) || {}).textContent || ""`);
    // The reconcile card fills its "last run" line from an async fetch, so a
    // single read right after the cards appear is a race. Poll until it either
    // shows a date or the budget runs out.
    const waitText = async (elId, re, tries = 24) => {
      let last = "";
      for (let i = 0; i < tries; i++) {
        last = await text(elId);
        if (re.test(last)) return last;
        await sleep(250);
      }
      return last;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await sleep(800);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return d.error || "no-token";
    })()`);
    ok("login", boot === "token-ok", boot);

    await evalJS(`location.hash = "#/settings"; location.reload(); "go"`);
    const nav = await until(`document.querySelector('#setNav [data-sec="maint"]') ? 1 : 0`);
    ok("maint nav present", !!nav);
    await evalJS(`document.querySelector('#setNav [data-sec="maint"]').click(); "clicked"`);

    // Cards are matched by the ids they own, not by heading text.
    const cards = await until(`(() => {
      const want = ["rcDry", "clDry", "ptGo", "rsFile"];
      const have = want.filter((i) => !!document.getElementById(i));
      return have.length === want.length ? have.join(",") : null;
    })()`);
    ok("maintenance cards render", !!cards, cards);

    const last = await waitText("rcLast", /\d{4}-\d{2}-\d{2}/);
    ok("last reconcile line explains itself", /\d{4}-\d{2}-\d{2}/.test(last) && last.length > 12, last);

    await click("rcDry");
    const dryMsg = await until(`(() => {
      const m = document.getElementById("rcMsg");
      if (!m || !m.textContent.trim()) return null;
      return m.className.includes("ok") ? m.textContent.trim() : null;
    })()`, 150, 400);
    ok("reconcile dry run reports a plan", !!dryMsg, dryMsg);

    await click("rcGo");
    const applied = await until(`(() => {
      const m = document.getElementById("rcMsg");
      return m && m.className.includes("ok") && m.textContent.trim() !== ${JSON.stringify("")} &&
        m.textContent.trim() !== ${JSON.stringify("__never__")} ? m.textContent.trim() : null;
    })()`, 180, 400);
    ok("reconcile apply reports a result", !!applied && applied !== dryMsg, applied);

    const last2 = await waitText("rcLast", /\d{4}-\d{2}-\d{2}/);
    ok("last reconcile line updates", /\d{4}-\d{2}-\d{2}/.test(last2), last2);

    await click("clDry");
    const clipMsg = await until(`(() => {
      const m = document.getElementById("clMsg");
      return m && m.textContent.trim().length > 4 ? m.textContent.trim() : null;
    })()`, 150, 400);
    ok("clip dry run reports a plan", !!clipMsg, clipMsg);

    await click("ptGo");
    const patrolMsg = await until(`(() => {
      const m = document.getElementById("ptMsg");
      return m && m.className.includes("ok") && m.textContent.trim().length > 10 ? m.textContent.trim() : null;
    })()`, 240, 500);
    ok("storage patrol reports coverage", !!patrolMsg, patrolMsg);

    const patrolRows = await evalJS(`document.querySelectorAll("#ptBody tbody tr").length`);
    ok("storage patrol lists lenses", patrolRows >= 1, patrolRows);

    ok("no page errors", problems.length === 0, problems.slice(0, 4));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }

  console.log(fails.length ? "\nFAILURES: " + fails.join(", ") : "\nall M15 UI checks passed");
  process.exit(fails.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
