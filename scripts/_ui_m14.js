// Headless-Chrome acceptance for M14: the "计划与保留" settings section —
// weekly plan CRUD through the UI plus per-type event retention.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9339;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--incognito", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m14-" + Date.now()),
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

    await evalJS(`location.hash = "#/settings"; location.reload(); "go"`);
    const nav = await until(`document.querySelector('#setNav [data-sec="plan"]') ? 1 : 0`, 80, 300);
    ok("plan nav present", !!nav);

    await evalJS(`document.querySelector('#setNav [data-sec="plan"]').click(); "clicked"`);
    const head = await until(`(() => { const h = document.querySelector("#view h3"); return h && /分时段计划/.test(h.textContent) ? h.textContent : null; })()`);
    ok("plan section renders", !!head, head);

    const shape = await evalJS(`(() => ({
      cards: document.querySelectorAll("#view .card").length,
      rows: document.querySelectorAll("#view table tbody tr").length,
      addBtn: !!document.getElementById("plAdd"),
      rtSave: !!document.getElementById("rtSave"),
      typeInputs: document.querySelectorAll('[id^="rt-"]').length,
    }))()`);
    ok("plan controls", shape.cards >= 2 && shape.addBtn && shape.rtSave && shape.typeInputs === 5, shape);

    // ---- create a plan through the modal ----------------------------------
    await evalJS(`document.getElementById("plAdd").click(); "opened"`);
    const modal = await until(`document.getElementById("planName") ? 1 : 0`);
    ok("plan modal opens", !!modal);

    await evalJS(`(() => {
      document.getElementById("planName").value = "验收计划-UI";
      document.getElementById("planStart").value = "22:30";
      document.getElementById("planEnd").value = "06:15";
      const lens = document.getElementById("planLens");
      if (lens.options.length > 1) lens.value = lens.options[1].value;
      document.getElementById("planAI").checked = false;
      document.getElementById("planNotify").checked = false;
      return "filled";
    })()`);
    const saved = await evalJS(`(async () => {
      const btn = document.getElementById("planSave");
      btn.click();
      for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const txt = document.querySelector("#view").textContent;
        if (/验收计划-UI/.test(txt) && !document.getElementById("planName")) return "saved";
      }
      return "";
    })()`);
    ok("plan created from UI", saved === "saved", saved);

    const row = await evalJS(`(() => {
      const tr = [...document.querySelectorAll("#view table tbody tr")].find((x) => /验收计划-UI/.test(x.textContent));
      if (!tr) return null;
      return { text: tr.textContent.replace(/\\s+/g, " ").trim(), cells: [...tr.children].map((c) => c.textContent.trim()) };
    })()`);
    ok("plan row listed", !!row, row && row.cells && row.cells.slice(0, 5));
    ok("plan window shows cross-midnight", !!(row && /22:30–06:15/.test(row.text)), row && row.cells && row.cells[2]);
    ok("plan lens labelled", !!(row && row.cells[4] && !/^全部镜头$/.test(row.cells[4].trim())), row && row.cells && row.cells[4]);

    // ---- toggle + delete through the UI -----------------------------------
    const disabled = await evalJS(`(async () => {
      const tr = [...document.querySelectorAll("#view table tbody tr")].find((x) => /验收计划-UI/.test(x.textContent));
      tr.querySelector("[data-plan-toggle]").click();
      for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const tr2 = [...document.querySelectorAll("#view table tbody tr")].find((x) => /验收计划-UI/.test(x.textContent));
        if (tr2 && /已停用/.test(tr2.textContent)) return "disabled";
      }
      return "";
    })()`);
    ok("plan toggles off", disabled === "disabled", disabled);

    const deleted = await evalJS(`(async () => {
      const tr = [...document.querySelectorAll("#view table tbody tr")].find((x) => /验收计划-UI/.test(x.textContent));
      tr.querySelector("[data-plan-del]").click();
      for (let i = 0; i < 20; i++) {
        await new Promise((r) => setTimeout(r, 200));
        const yes = document.querySelector("[data-yes]");
        if (yes) { yes.click(); break; }
      }
      for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 250));
        if (!/验收计划-UI/.test(document.querySelector("#view").textContent)) return "gone";
      }
      return "";
    })()`);
    ok("plan deleted from UI", deleted === "gone", deleted);

    // ---- per-type retention save ------------------------------------------
    const rtSaved = await evalJS(`(async () => {
      const inp = document.getElementById("rt-person");
      const before = inp.value;
      inp.value = "45";
      document.getElementById("rtSave").click();
      for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 250));
        const r = await fetch("/api/settings", { headers: { Authorization: "Bearer " + localStorage.getItem("kanjia_token") } });
        const d = await r.json();
        const v = ((d.settings || d).event_retain_by_type || {}).person;
        if (v === 45) {
          await fetch("/api/settings", { method: "PUT", headers: {
            "Content-Type": "application/json", Authorization: "Bearer " + localStorage.getItem("kanjia_token") },
            body: JSON.stringify({ event_retain_by_type: before && before !== "0" ? { person: Number(before) } : {} }) });
          return "saved";
        }
      }
      return "";
    })()`);
    ok("retention saved from UI", rtSaved === "saved", rtSaved);

    await sleep(300);
    ok("no page errors", problems.length === 0, problems);

    // cleanup: remove any leftover plan
    await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const r = await fetch("/api/schedules", { headers: { Authorization: "Bearer " + t } });
      const d = await r.json();
      for (const sc of d.schedules || []) {
        if (/验收计划-UI/.test(sc.name)) {
          await fetch("/api/schedules/" + sc.id, { method: "DELETE", headers: { Authorization: "Bearer " + t } });
        }
      }
      return "cleaned";
    })()`);
  } finally {
    try { ws && ws.close(); } catch (_) {}
    try { chrome.kill(); } catch (_) {}
  }

  console.log();
  if (fails.length) {
    console.log("failures:", fails.join(", "));
    process.exit(1);
  }
  console.log("all M14 UI checks passed");
}

main().catch((e) => { console.error(e); process.exit(1); });
