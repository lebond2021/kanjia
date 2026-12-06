// Verifies the "camera on another network" affordance: the live tile explains
// itself instead of spinning, and the camera list marks the camera.
const { spawn } = require("child_process");
const fs = require("fs");
const path = require("path");

const PORT = Number(process.env.CDP_PORT || 9376);
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PROFILE = path.join(process.env.TEMP || ".", "kanjia-away-" + Date.now());

if (!PASS) {
  console.error("KANJIA_PASS is required");
  process.exit(2);
}

const checks = [];
function check(name, ok, detail) {
  checks.push({ name, ok: !!ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " - " + detail : ""}`);
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new",
    "--remote-debugging-port=" + PORT,
    "--user-data-dir=" + PROFILE,
    "--no-first-run",
    "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required",
    "--window-size=1440,900",
    "about:blank",
  ], { stdio: "ignore" });

  let target = null;
  for (let i = 0; i < 60 && !target; i++) {
    await sleep(250);
    try {
      const list = await (await fetch(`http://127.0.0.1:${PORT}/json/list`)).json();
      target = list.find((t) => t.type === "page");
    } catch (_) {}
  }
  if (!target) throw new Error("chrome did not start");

  const ws = new WebSocket(target.webSocketDebuggerUrl);
  let id = 0;
  const pending = new Map();
  const events = [];
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (msg.id && pending.has(msg.id)) {
      const { res, rej } = pending.get(msg.id);
      pending.delete(msg.id);
      msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
    } else if (msg.method) {
      events.push(msg);
    }
  };
  await new Promise((r) => (ws.onopen = r));

  const send = (method, params) =>
    new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params: params || {} }));
    });

  const evalJs = async (expr) => {
    const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + " " + (r.exceptionDetails.exception || {}).description);
    return r.result.value;
  };

  const waitFor = async (expr, tries = 60, gap = 250) => {
    for (let i = 0; i < tries; i++) {
      const v = await evalJs(expr).catch(() => null);
      if (v) return v;
      await sleep(gap);
    }
    return null;
  };

  await send("Page.enable");
  await send("Runtime.enable");
  await send("Network.enable");
  await send("Page.navigate", { url: BASE + "/" });
  await waitFor("!!document.querySelector('#loginUser')", 120);

  // The form only does something once the module has attached its listener; a
  // submit before that is a native form post and lands back on the login page
  // with no token. Retry until the token sticks.
  let loggedIn = false;
  for (let i = 0; i < 8 && !loggedIn; i++) {
    await evalJs(`(() => {
      const u = document.querySelector('#loginUser');
      const p = document.querySelector('#loginPass');
      if (!u || !p) return false;
      u.value = ${JSON.stringify(USER)};
      p.value = ${JSON.stringify(PASS)};
      document.querySelector('#loginForm').dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
      return true;
    })()`).catch(() => false);
    await sleep(1200);
    loggedIn = await evalJs("!!localStorage.getItem('kanjia_token') && !!document.querySelector('.tabs')").catch(() => false);
  }
  check("logged in", !!loggedIn);

  // The away panel only exists when a camera is registered but has no LAN
  // address. That camera was removed from this account, so skip instead of
  // reporting six failures that describe the environment, not the code.
  const hasAway = await evalJs(`fetch('/api/cameras', { headers: { Authorization: 'Bearer ' + localStorage.getItem('kanjia_token') } })
    .then((r) => r.json())
    .then((d) => (d.cameras || []).some((c) => c.source !== 'rtsp' && !c.host))
    .catch(() => false)`);
  if (!hasAway) {
    console.log("SKIP no remote camera on this account: the away panel cannot be exercised");
    process.exit(0);
  }

  // --- live page -----------------------------------------------------------
  // Click, look, click again: boot() may still be fetching cameras when the
  // first click lands, and a view rendered without data paints nothing.
  let tiles = 0;
  for (let i = 0; i < 12 && !tiles; i++) {
    // Bounce through another tab: clicking the tab we are already on does not
    // fire hashchange, so a view that painted before the data arrived would
    // stay blank forever.
    await evalJs("document.querySelector('[data-tab=overview]').click(); true");
    await sleep(400);
    await evalJs("document.querySelector('[data-tab=live]').click(); true");
    await sleep(700);
    tiles = await evalJs("document.querySelectorAll('.tile').length").catch(() => 0);
  }
  check("live tiles render", tiles > 0, "tiles=" + tiles);

  const away = await waitFor(`(() => {
    const t = [...document.querySelectorAll('.tile')].find((n) => n.querySelector('[data-role="away"]') && !n.querySelector('[data-role="away"]').classList.contains('hide'));
    if (!t) return null;
    return { badge: (t.querySelector('[data-role="state"]') || {}).textContent || "", text: (t.querySelector('.away-t') || {}).textContent || "" };
  })()`, 60);
  check("a tile explains the remote camera", !!away, away ? JSON.stringify(away) : "no away panel");
  check("its badge says the camera is remote", away && away.badge.trim() === "异地", away && away.badge);
  check("the panel says why", away && away.text.includes("别的网络"), away && away.text);

  const spinning = await evalJs(`(() => {
    const t = [...document.querySelectorAll('.tile')].find((n) => n.querySelector('[data-role="away"]') && !n.querySelector('[data-role="away"]').classList.contains('hide'));
    if (!t) return null;
    const off = t.querySelector('[data-role="offline"]');
    return { spinnerHidden: !!off && off.classList.contains('hide'), rtcDisabled: !!t.querySelector('[data-act="rtc"]') && t.querySelector('[data-act="rtc"]').disabled };
  })()`);
  check("the spinner is not left running", spinning && spinning.spinnerHidden, JSON.stringify(spinning));
  check("buttons that need a stream are disabled", spinning && spinning.rtcDisabled, JSON.stringify(spinning));

  // --- camera list ---------------------------------------------------------
  for (let i = 0; i < 12; i++) {
    await evalJs("document.querySelector('[data-tab=overview]').click(); true");
    await sleep(300);
    await evalJs("document.querySelector('[data-tab=cameras]').click(); true");
    await sleep(600);
    if (await evalJs("document.querySelectorAll('[data-cam]').length").catch(() => 0)) break;
  }
  const badge = await waitFor(`(() => {
    const cards = [...document.querySelectorAll('[data-cam]')];
    const hit = cards.find((c) => [...c.querySelectorAll('.badge')].some((b) => b.textContent.trim() === '异地'));
    return hit ? hit.querySelector('h3').textContent.trim() : null;
  })()`, 80);
  check("the camera list marks it", !!badge, badge);

  const errors = events.filter((e) => e.method === "Runtime.exceptionThrown");
  check("no page errors", errors.length === 0, "count=" + errors.length);

  ws.close();
  chrome.kill();
  const failed = checks.filter((c) => !c.ok);
  console.log(failed.length ? `\n${failed.length} FAILED` : "\nall away-camera checks passed");
  process.exit(failed.length ? 1 : 0);
}

main().catch((e) => {
  console.error("error:", e.message);
  process.exit(2);
});
