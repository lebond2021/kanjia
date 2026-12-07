// UI check + screenshots: the ops page (audit trail + disk health).
//   KANJIA_PASS=... node scripts/_ui_ops.js
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9395);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUTDIR = path.resolve(process.env.OUTDIR || "runs/ops");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " — " + detail : ""}`);
}

async function main() {
  fs.mkdirSync(OUTDIR, { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ops-" + Date.now()),
    "--no-first-run", "--window-size=1440,1000", "about:blank"], { stdio: "ignore" });
  try {
    await sleep(2500);
    const list = await (await fetch(`${CDP}/json/list`)).json();
    const page = list.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    const ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
    };
    const send = (method, params = {}) => new Promise((res) => {
      const mid = ++id; pending.set(mid, res); ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJs = async (expr) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.result && r.result.exceptionDetails) {
        throw new Error(r.result.exceptionDetails.text + " " + JSON.stringify(r.result.exceptionDetails.exception));
      }
      return r.result?.result?.value;
    };
    const shot = async (name) => {
      const r = await send("Page.captureScreenshot", { format: "png" });
      const file = path.join(OUTDIR, name);
      fs.writeFileSync(file, Buffer.from(r.result.data, "base64"));
      return file;
    };

    await send("Page.enable"); await send("Runtime.enable");
    await send("Page.addScriptToEvaluateOnNewDocument", {
      source: "window.__errs=[];addEventListener('error',e=>window.__errs.push(String(e.message)));" +
        "addEventListener('unhandledrejection',e=>window.__errs.push(String(e.reason&&e.reason.message||e.reason)));",
    });
    await send("Page.navigate", { url: `${BASE}/` });
    await sleep(2000);
    for (let i = 0; i < 5; i++) {
      await evalJs(`(() => { const u=document.querySelector("#loginUser"),p=document.querySelector("#loginPass");
        if(!u||!p) return false; u.value="admin"; p.value=${JSON.stringify(PASS)};
        document.querySelector("#loginForm").dispatchEvent(new Event("submit",{cancelable:true,bubbles:true})); return true; })()`);
      await sleep(1500);
      if (await evalJs(`localStorage.getItem("kanjia_token")||""`)) break;
    }

    // The tab has to exist in the nav before anything else can be checked.
    const tab = await evalJs(`(() => { const a=document.querySelector('#nav a[data-tab="ops"]');
      return a ? a.textContent.trim() : ""; })()`);
    check("nav has an ops tab", tab.includes("运维"), tab);

    await evalJs(`location.hash = "#/ops"`);
    let rows = 0;
    for (let i = 0; i < 40; i++) {
      await sleep(400);
      rows = await evalJs(`document.querySelectorAll("#opsAuditList tbody tr").length`);
      if (rows > 0) break;
    }
    check("audit table has rows", rows > 0, `rows=${rows}`);

    const firstRow = await evalJs(`(() => { const t=document.querySelector("#opsAuditList tbody tr");
      return t ? [...t.children].map(td=>td.textContent.trim()) : []; })()`);
    check("row shows time, actor, action, detail, ip", firstRow.length === 5 && firstRow[1].length > 0,
      JSON.stringify(firstRow));
    // Not every action is dotted: "login" and "logout" are single words.
    check("action is rendered", (firstRow[2] || "").length > 2, firstRow[2]);

    // Facets: the actor dropdown is filled from what the trail actually holds.
    const actors = await evalJs(`[...document.querySelectorAll("#opsActor option")].map(o=>o.value)`);
    check("actor filter lists real actors", actors.length > 2 && actors[0] === "", JSON.stringify(actors.slice(0, 5)));

    await evalJs(`(() => { const s=document.querySelector("#opsActor"); s.value=${JSON.stringify(actors[1])};
      s.dispatchEvent(new Event("change",{bubbles:true})); return true; })()`);
    let actorsInRows = [];
    for (let i = 0; i < 30; i++) {
      await sleep(300);
      actorsInRows = await evalJs(`[...document.querySelectorAll("#opsAuditList tbody tr")].map(tr=>tr.children[1].textContent.trim())`);
      if (actorsInRows.length && actorsInRows.every((a) => a === actors[1])) break;
    }
    check("filtering by actor narrows the rows", actorsInRows.length > 0 && actorsInRows.every((a) => a === actors[1]),
      `${actors[1]}: ${actorsInRows.length} rows`);

    // Back to everyone, then page forward.
    await evalJs(`(() => { const s=document.querySelector("#opsActor"); s.value="";
      s.dispatchEvent(new Event("change",{bubbles:true})); return true; })()`);
    await sleep(1200);
    const before = await evalJs(`document.querySelectorAll("#opsAuditList tbody tr").length`);
    const hasMore = await evalJs(`!!document.querySelector("#opsMore")`);
    if (hasMore) {
      await evalJs(`document.querySelector("#opsMore").click()`);
      let after = before;
      for (let i = 0; i < 30; i++) {
        await sleep(300);
        after = await evalJs(`document.querySelectorAll("#opsAuditList tbody tr").length`);
        if (after > before) break;
      }
      check("load more appends a page", after > before, `${before} -> ${after}`);
    } else {
      check("load more appends a page", true, "trail fits in one page");
    }

    await evalJs(`location.hash = "#/ops?tab=audit"`);
    await sleep(600);
    const auditShot = await shot("audit.png");

    // Disks: the tab shows what is physically there and what SMART says.
    await evalJs(`(() => { const b=[...document.querySelectorAll("#opsTabs button")].find(x=>x.dataset.tab==="disks");
      b.click(); return true; })()`);
    let diskRows = 0;
    for (let i = 0; i < 40; i++) {
      await sleep(400);
      diskRows = await evalJs(`document.querySelectorAll("#opsDiskList tbody tr").length`);
      if (diskRows > 0) break;
    }
    check("disk table lists devices", diskRows > 0, `rows=${diskRows}`);

    const diskInfo = await evalJs(`(() => {
      const rows=[...document.querySelectorAll("#opsDiskList tbody tr")];
      const cells=rows.map(tr=>[...tr.children].map(td=>td.textContent.trim()));
      return { count: rows.length, first: cells[0]||[], healths: cells.map(c=>c[7]||"") };
    })()`);
    check("disk row has device, model, size", (diskInfo.first[0] || "").startsWith("sd") && /TB|GB/.test(diskInfo.first[2] || ""),
      JSON.stringify(diskInfo.first.slice(0, 3)));
    check("no cell renders undefined", !diskInfo.first.some((c) => c === "undefined"), JSON.stringify(diskInfo.first));
    const healthy = diskInfo.healths.filter((h) => h.includes("正常")).length;
    check("SMART health is rendered", healthy > 0, `${healthy}/${diskInfo.count} normal`);

    const note = await evalJs(`(document.querySelector("#opsDiskNote")||{}).textContent||""`);
    const smartOn = healthy > 0;
    check("missing smartctl is explained, not silent", smartOn ? note.trim() === "" : note.includes("smartctl"),
      note.trim().slice(0, 40));

    const diskShot = await shot("disks.png");

    const errs = await evalJs(`window.__errs`);
    check("no page errors", Array.isArray(errs) && errs.length === 0, JSON.stringify(errs));

    console.log(`screenshots: ${auditShot} ${diskShot}`);
  } finally {
    child.kill();
  }
  const bad = results.filter((r) => !r.ok);
  console.log(bad.length ? `FAILED ${bad.length}/${results.length}` : `all ${results.length} checks passed`);
  process.exit(bad.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
