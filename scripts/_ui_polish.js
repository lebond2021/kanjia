// UI polish acceptance: design tokens, page shells, icon sprite, contrast,
// focus ring, responsive overflow and touch targets.
//
//   $env:KANJIA_PASS="..."; node scripts/_ui_polish.js
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9334;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const ROUTES = ["overview", "live", "playback", "events", "cameras", "settings"];

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-polish-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  const fails = [];
  const ok = (name, cond, detail) => {
    console.log((cond ? "ok   " : "FAIL ") + name + (detail === undefined ? "" : "  " + JSON.stringify(detail)));
    if (!cond) fails.push(name);
  };

  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const problems = [];
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
        return;
      }
      if (msg.method === "Runtime.exceptionThrown") {
        const d = msg.params.exceptionDetails;
        problems.push("exception: " + ((d.exception && (d.exception.description || d.exception.value)) || d.text));
      }
      if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
        problems.push("console: " + msg.params.args.map((a) => a.value || a.description || a.type).join(" "));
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
      return out.result.value;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await sleep(800);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return "login-failed:" + JSON.stringify(d);
    })()`);
    ok("login", boot === "token-ok", boot);
    await evalJS(`location.href = ${JSON.stringify(APP)}`);
    await sleep(2800);

    // ---- 1. design tokens actually resolve -----------------------------------
    const tok = await evalJS(`(() => {
      const cs = getComputedStyle(document.documentElement);
      const names = ["--bg","--surface","--text","--faint","--ok","--danger","--sp-4","--r-md","--fs-base","--ring"];
      const out = {};
      for (const n of names) out[n] = cs.getPropertyValue(n).trim();
      return { out, bodyBg: getComputedStyle(document.body).backgroundColor };
    })()`);
    const missing = Object.entries(tok.out).filter(([, v]) => !v).map(([k]) => k);
    ok("tokens resolve", missing.length === 0, { missing, bodyBg: tok.bodyBg });
    ok("body uses --bg", tok.bodyBg === "rgb(11, 14, 19)", tok.bodyBg);

    // ---- 2. contrast of the dimmest text on a card ---------------------------
    const ratio = await evalJS(`(() => {
      const lum = (hex) => {
        const n = hex.replace("#","");
        const v = [0,2,4].map((i) => parseInt(n.slice(i,i+2),16)/255)
          .map((c) => c <= 0.03928 ? c/12.92 : Math.pow((c+0.055)/1.055, 2.4));
        return 0.2126*v[0] + 0.7152*v[1] + 0.0722*v[2];
      };
      const cs = getComputedStyle(document.documentElement);
      const a = lum(cs.getPropertyValue("--faint").trim());
      const b = lum(cs.getPropertyValue("--surface").trim());
      const hi = Math.max(a,b), lo = Math.min(a,b);
      return Number(((hi + 0.05)/(lo + 0.05)).toFixed(2));
    })()`);
    ok("faint text contrast >= 4.5", ratio >= 4.5, ratio);

    // ---- 3. every page has a shell, icons, and no horizontal overflow --------
    for (const w of [1440, 1024, 390]) {
      await send("Emulation.setDeviceMetricsOverride", { width: w, height: 900, deviceScaleFactor: 1, mobile: w <= 390 });
      if (w <= 390) await send("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 5 });
      // Switching metrics mid-session leaves the SPA in a half-relaid state (views come up
      // empty), so each width gets a fresh boot — that is also what a real phone does.
      await send("Page.reload");
      for (let i = 0; i < 40; i++) {
        if (await evalJS(`!!document.querySelector("#app:not(.hide) #view")`)) break;
        await sleep(150);
      }
      for (const r of ROUTES) {
        await evalJS(`location.hash = "#/${r}"`);
        // Overview awaits /api/storage + /api/events; a fixed sleep samples the skeleton
        // whenever the link is slow, so poll for the shell instead.
        for (let i = 0; i < 30; i++) {
          const ready = await evalJS(`!!document.querySelector("#view .page-head")`);
          if (ready) break;
          await sleep(200);
        }
        await sleep(300);
        const s = await evalJS(`(() => {
          const head = document.querySelector("#view .page-head");
          return {
            head: !!head,
            title: head ? head.querySelector("h2").textContent.trim() : "",
            icons: document.querySelectorAll("#view svg.ic").length,
            overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
            nodes: document.querySelectorAll("#view *").length,
          };
        })()`);
        ok(`${r}@${w} shell`, s.head && s.title.length > 0, s);
        ok(`${r}@${w} icons`, s.icons > 0, s.icons);
        ok(`${r}@${w} no h-overflow`, s.overflow <= 1, s.overflow);
      }
    }
    await send("Emulation.clearDeviceMetricsOverride");

    // ---- 4. keyboard focus ring ---------------------------------------------
    await evalJS(`location.hash = "#/overview"`);
    await sleep(900);
    const ring = await evalJS(`(() => {
      const a = document.querySelector("#nav a");
      a.focus();
      const cs = getComputedStyle(a);
      return { shadow: cs.boxShadow, outline: cs.outlineWidth, active: document.activeElement === a };
    })()`);
    ok("focus visible ring", ring.active && ring.shadow !== "none", ring);

    // ---- 5. touch targets on a phone viewport -------------------------------
    await send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await evalJS(`location.hash = "#/events"`);
    await sleep(1300);
    const touch = await evalJS(`(() => {
      const els = Array.from(document.querySelectorAll("#view button, #view a.btn, #nav a"));
      const small = els.map((e) => ({ t: (e.textContent || "").trim().slice(0, 12), h: Math.round(e.getBoundingClientRect().height) }))
        .filter((x) => x.h > 0 && x.h < 32);
      return { count: els.length, small: small.slice(0, 8) };
    })()`);
    ok("touch targets >= 32px", touch.small.length === 0, touch);

    ok("no runtime problems", problems.length === 0, problems.slice(0, 6));
  } finally {
    try { chrome.kill(); } catch (_) {}
  }

  console.log(fails.length ? `\n${fails.length} FAILED: ${fails.join(", ")}` : "\nall polish checks passed");
  process.exit(fails.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(2); });
