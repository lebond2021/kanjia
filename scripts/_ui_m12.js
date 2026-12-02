// Headless-Chrome acceptance for M12: settings → 共享与接入 / 备份与诊断, plus
// the standalone share viewer (no session) rendering real tiles.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9336;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m12-" + Date.now()),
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
    if (!version) throw new Error("chrome did not expose CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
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
    const until = async (expr, tries = 60, gap = 250) => {
      for (let i = 0; i < tries; i++) {
        const v = await evalJS(expr).catch(() => null);
        if (v) return v;
        await sleep(gap);
      }
      return null;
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

    // ---- settings: 共享与接入 ------------------------------------------------
    await evalJS(`location.hash = "#/settings?sec=share"; location.reload(); "go"`);
    await sleep(1200);
    const shareReady = await until(`document.querySelector("#bdAdd") && document.querySelector("#akAdd") ? 1 : 0`);
    ok("share section renders", !!shareReady);

    const shareShape = await evalJS(`(() => ({
      nav: !!document.querySelector('#setNav a[data-sec="share"].on'),
      lensBoxes: document.querySelectorAll("[data-bd-lens]").length,
      boardsTable: document.querySelectorAll("#setBody table").length,
      addBtns: ["bdAdd", "akAdd"].filter((i) => document.getElementById(i)).length,
    }))()`);
    ok("share controls", shareShape.nav && shareShape.lensBoxes >= 1 && shareShape.addBtns === 2, shareShape);

    const created = await evalJS(`(async () => {
      const set = (sel, v) => { const e = document.querySelector(sel); e.value = v; e.dispatchEvent(new Event("input", { bubbles: true })); };
      set("#bdName", "UI 验收看板");
      const box = document.querySelector("[data-bd-lens]");
      box.checked = true;
      document.getElementById("bdAdd").click();
      for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 200));
        const input = document.querySelector("#lnkVal");
        if (input && input.value.includes("/share/")) return input.value;
      }
      return "";
    })()`);
    ok("board created from UI", typeof created === "string" && created.includes("/share/"), created);
    await evalJS(`document.querySelector("#lnkClose") ? (document.querySelector("#lnkClose").click(), 1) : 0`);

    const rowThere = await until(`[...document.querySelectorAll("#setBody tbody tr")].some((tr) => tr.textContent.includes("UI 验收看板")) ? 1 : 0`);
    ok("board listed", !!rowThere);

    // ---- settings: 备份与诊断 ------------------------------------------------
    await evalJS(`document.querySelector('#setNav a[data-sec="maint"]').click(); "clicked"`);
    const maint = await until(`document.querySelector("#bkExport") && document.querySelector("#dgExport") && document.querySelector("#rsFile") ? 1 : 0`);
    ok("maint section renders", !!maint);
    const maintText = await evalJS(`document.querySelector("#setBody").innerText.slice(0, 400)`);
    ok("maint explains restore", /pre-restore|data\/backup/.test(maintText), maintText.slice(0, 120));

    // ---- share viewer (no session) -----------------------------------------
    const shareURL = created.replace(/^https?:\/\/[^/]+/, "");
    await send("Page.navigate", { url: APP.replace(/\/$/, "") + shareURL });
    await sleep(1000);
    // The page ships a placeholder heading; wait for the config fetch to replace
    // it instead of sampling the placeholder and calling it a failure.
    const shareName = await until(`(() => {
      const t = (document.getElementById("shName") || {}).textContent || "";
      return t.includes("UI 验收看板") ? t : null;
    })()`, 40, 400);
    ok("share page loads", !!shareName && shareName.includes("UI 验收看板"), shareName);

    const tiles = await until(`document.querySelectorAll("#shGrid .share-tile video").length`);
    ok("share tiles", tiles >= 1, tiles);

    // First frame proves the token-scoped live path really streams H.264.
    const frame = await until(`(() => {
      const v = document.querySelector("#shGrid video");
      return v && v.readyState >= 2 && v.videoWidth > 0 ? { w: v.videoWidth, t: Math.round(v.currentTime * 10) / 10 } : null;
    })()`, 60, 400);
    ok("share video decodes", !!frame, frame);

    const evStrip = await evalJS(`(() => ({
      hidden: document.getElementById("shEvents").hidden,
      items: document.querySelectorAll("#shEvStrip .share-ev").length,
    }))()`);
    ok("share events strip", evStrip.hidden === false && evStrip.items >= 0, evStrip);

    const tokenized = await evalJS(`(() => {
      const links = [...document.querySelectorAll("a[href], script[src], link[href]")].map((e) => e.src || e.href);
      return links.filter((u) => /\\/assets\\//.test(u) && !/\\?v=/.test(u));
    })()`);
    ok("share assets versioned", tokenized.length === 0, tokenized);

    ok("no page errors", problems.length === 0, problems.slice(0, 4));

    // ---- cleanup -----------------------------------------------------------
    const cleanup = await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const h = { Authorization: "Bearer " + t };
      const r = await fetch("/api/boards", { headers: h });
      const d = await r.json();
      let n = 0;
      for (const b of d.boards || []) {
        if (b.name === "UI 验收看板") {
          await fetch("/api/boards/" + encodeURIComponent(b.id), { method: "DELETE", headers: h });
          n++;
        }
      }
      return n;
    })()`).catch(() => -1);
    ok("cleanup", cleanup >= 1, cleanup);
  } finally {
    try { ws && ws.close(); } catch (_) { /* ignore */ }
    chrome.kill();
  }

  console.log(fails.length ? `\n${fails.length} failure(s): ${fails.join(", ")}` : "\nall M12 UI checks passed");
  process.exit(fails.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(2); });
