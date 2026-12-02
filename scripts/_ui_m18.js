// UI check: Settings -> AI -> per-kind thresholds + static suppression line (M18).
//
// Assertions stay ASCII on purpose (id lookups, numbers, pixel counts): an earlier
// round corrupted Chinese literals in this file and the checks silently looked for
// text that no longer existed.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9348;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-m18-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  let ws = null;
  let id = 0;
  const pending = new Map();
  const errors = [];

  const send = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      const mid = ++id;
      pending.set(mid, { resolve, reject });
      ws.send(JSON.stringify({ id: mid, method, params, sessionId }));
    });

  try {
    let target = null;
    for (let i = 0; i < 60 && !target; i++) {
      try {
        const r = await fetch(`http://127.0.0.1:${PORT}/json/list`);
        const list = await r.json();
        target = list.find((t) => t.type === "page");
      } catch { /* not up yet */ }
      if (!target) await sleep(250);
    }
    if (!target) throw new Error("devtools never came up");

    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => {
      ws.addEventListener("open", res, { once: true });
      ws.addEventListener("error", () => rej(new Error("ws error")), { once: true });
    });
    ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(ev.data.toString());
      if (msg.id && pending.has(msg.id)) {
        const p = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? p.reject(new Error(msg.error.message)) : p.resolve(msg.result);
        return;
      }
      if (msg.method === "Runtime.exceptionThrown") errors.push(msg.params.exceptionDetails.text);
      if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
        errors.push((msg.params.args || []).map((a) => a.value || a.description || "").join(" "));
      }
    });
    await send("Runtime.enable");
    await send("Page.enable");

    const evalJs = async (expr) => {
      const r = await send("Runtime.evaluate", {
        expression: expr, awaitPromise: true, returnByValue: true,
      });
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + " " + expr.slice(0, 60));
      return r.result.value;
    };

    const goto = async (url) => {
      await send("Page.navigate", { url });
      await sleep(1600);
    };

    await goto(APP);
    await evalJs(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const j = await r.json();
      if (!j.token) throw new Error("login failed");
      localStorage.setItem("kanjia_token", j.token);
      return j.token.length;
    })()`);

    // Make sure the baseline matches the documented defaults before asserting.
    try {
      const lr = await fetch(APP + "/api/auth/login", { method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: PASS }) });
      const lj = await lr.json();
      if (lj.token) {
        const cur = await (await fetch(APP + "/api/settings", { headers: { Authorization: "Bearer " + lj.token } })).json();
        const sc = (cur && cur.ai_class_min_score) || {};
        if (Math.abs((sc.pet ?? 0.35) - 0.35) > 1e-6) {
          await fetch(APP + "/api/settings", { method: "PUT",
            headers: { "Content-Type": "application/json", Authorization: "Bearer " + lj.token },
            body: JSON.stringify({ ai_class_min_score: { person: sc.person ?? 0.45, pet: 0.35, vehicle: sc.vehicle ?? 0.5 } }) });
          await sleep(4000);
        }
      }
    } catch { /* best effort */ }
    await evalJs(`location.hash = "#/settings"; location.reload(); "go"`); await sleep(2500); await evalJs(`document.querySelector('#setNav [data-sec="ai"]').click(); "clicked"`); await sleep(2500);

    const card = await evalJs(`(() => {
      const p = document.getElementById("aTp"), pet = document.getElementById("aTpet"), v = document.getElementById("aTv");
      if (!p || !pet || !v) return { ok: false };
      const save = document.getElementById("aSave");
      return { ok: true, person: p.value, pet: pet.value, vehicle: v.value, hasSave: !!save };
    })()`);
    check("per-kind threshold card renders", card.ok, JSON.stringify(card));
    check("per-kind defaults person=0.45 pet=0.35 vehicle=0.5",
      card.ok && card.person === "0.45" && card.pet === "0.35" && card.vehicle === "0.5");
    check("per-kind save button present", !!(card.ok && card.hasSave));

    let kv = { ok: false };
    for (let i = 0; i < 12; i++) {
      kv = await evalJs(`(() => {
        const dts = [...document.querySelectorAll("dt")].map((n) => n.textContent.trim());
        const idx = dts.findIndex((t) => t.indexOf("\\u56fa\\u5b9a\\u76ee\\u6807\\u6291\\u5236") >= 0);
        if (idx < 0) return { ok: false, dts: dts.length };
        const dd = document.querySelectorAll("dd")[idx];
        const text = dd ? dd.textContent.trim() : "";
        return { ok: /\\d/.test(text), text: text };
      })()`);
      if (kv.ok) break;
      await sleep(1000);
    }
    check("static suppression row shown", kv.ok, kv.ok ? kv.text : "missing");

    async function relogin() {
      for (let i = 0; i < 12; i++) {
        const r = await evalJs(`(async () => {
          try {
            const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
            const j = await r.json();
            if (j.token) { localStorage.setItem("kanjia_token", j.token); return "ok"; }
            return "fail";
          } catch { return "retry"; }
        })()`);
        if (r === "ok") return true;
        await sleep(1200);
      }
      return false;
    }

    // Round-trip the pet threshold through the API via the UI inputs.
    // The page reloads when settings are applied, so polling must happen on the Node side.
    async function pollSettings(want) {
      for (let i = 0; i < 25; i++) {
        await sleep(1200);
        try {
          const lr = await fetch(APP + "/api/auth/login", { method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ username: "admin", password: PASS }) });
          const lj = await lr.json();
          if (!lj.token) continue;
          const r = await fetch(APP + "/api/settings", { headers: { Authorization: "Bearer " + lj.token } });
          const j = await r.json();
          const sc = j && j.ai_class_min_score;
          if (sc && Math.abs(sc.pet - want) < 1e-6) return sc;
        } catch { /* server restarting */ }
      }
      return null;
    }

    await relogin();
    await evalJs(`(() => { window.__save = null; const of = window.fetch; window.fetch = async (u, o) => { const r = await of(u, o); try { if (String(u).indexOf("/api/settings") >= 0 && o && o.method === "PUT") { window.__save = { status: r.status, body: (await r.clone().text()).slice(0, 200) }; } } catch {} return r; }; return "hooked"; })()`);
    await evalJs(`(() => { const p = document.getElementById("aTpet"); if (!p) return "no input"; p.value = "0.33"; document.getElementById("aSave").click(); return "clicked"; })()`);
    const saved = await pollSettings(0.33);
    check("saving pet threshold reaches the API", !!saved, JSON.stringify(saved));

    await goto(APP);
    await sleep(1200);
    await relogin();
    await evalJs(`location.hash = "#/settings"; location.reload(); "go"`);
    await sleep(2500);
    for (let i = 0; i < 12; i++) {
      const ready = await evalJs(`(() => {
        if (!localStorage.getItem("kanjia_token")) return "noauth";
        const nav = document.querySelector('#setNav [data-sec="ai"]');
        if (!nav) return "nav";
        nav.click();
        return document.getElementById("aTpet") ? "ok" : "clicked";
      })()`);
      if (ready === "ok") break;
      await sleep(1000);
    }
    await evalJs(`(() => { const p = document.getElementById("aTpet"); if (!p) return "no input"; p.value = "0.35"; document.getElementById("aSave").click(); return "clicked"; })()`);
    const restored = await pollSettings(0.35);
    check("pet threshold restored to 0.35", !!restored, JSON.stringify(restored));
    check("no page errors", errors.length === 0, JSON.stringify(errors.slice(0, 3)));

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `${failed.length} check(s) failed` : "all M18 UI checks passed");
    if (failed.length) process.exitCode = 1;
  } finally {
    try { ws && ws.close(); } catch { /* ignore */ }
    chrome.kill();
  }
}

main().catch((e) => { console.error("fatal:", e.message); process.exit(1); });
