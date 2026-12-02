// Headless-Chrome acceptance for M10: dashboard without video, nine settings
// sections, storage panel, AI self-test, per-lens override dialog.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9331;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m10-" + Date.now()),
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
      if (msg.method === "Network.loadingFailed" && !String(msg.params.errorText).includes("ERR_ABORTED")) {
        problems.push("request failed: " + msg.params.errorText);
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
    await send("Network.enable");
    await sleep(1200);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return "login-failed:" + JSON.stringify(d);
    })()`);
    ok("login", boot === "token-ok", boot);

    await evalJS(`location.href = ${JSON.stringify(APP)}`);
    await sleep(2200);

    // ---- overview: no video, no preview polling, lens status table ----
    await evalJS(`location.hash = "#/overview"`);
    await sleep(2600);
    const ov = await evalJS(`(() => ({
      videos: document.querySelectorAll("#view video").length,
      previews: document.querySelectorAll("[data-preview]").length,
      snapImgs: document.querySelectorAll("#view img.snap").length,
      lensRows: document.querySelectorAll("#view [data-open]").length,
      cards: document.querySelectorAll("#view .card").length,
      hugeText: (document.getElementById("view").textContent || "").length,
      recPath: (document.querySelector("#view .kv dd .mono") || {}).textContent || "",
      meter: !!document.querySelector("#view .meter > div"),
      storageRows: document.querySelectorAll("#view .card table tbody tr").length,
    }))()`);
    ok("overview has no video", ov.videos === 0 && ov.previews === 0 && ov.snapImgs === 0, ov);
    ok("overview lens status rows", ov.lensRows >= 1, ov.lensRows);
    ok("overview storage meter", ov.meter === true && ov.storageRows >= 1, ov.storageRows);

    // ---- settings: every section renders ----
    const sections = ["rec", "motion", "ai", "stream", "rtsp", "hook", "xiaomi", "acct", "about"];
    await evalJS(`location.hash = "#/settings"`);
    await sleep(2000);
    for (const sec of sections) {
      await evalJS(`document.querySelector('#setNav a[data-sec="${sec}"]').click()`);
      await sleep(sec === "motion" || sec === "about" ? 1800 : 900);
      const r = await evalJS(`(() => {
        const b = document.getElementById("setBody");
        return {
          sec: ${JSON.stringify(sec)},
          on: (document.querySelector("#setNav a.on") || {}).dataset ? document.querySelector("#setNav a.on").dataset.sec : "",
          nodes: b.querySelectorAll("*").length,
          cards: b.querySelectorAll(".card").length,
          text: b.textContent.trim().length,
          inputs: b.querySelectorAll("input,select").length,
          zones: b.querySelectorAll("#zGrid > div").length,
          spin: b.textContent.includes("加载中"),
        };
      })()`);
      ok(`settings/${sec}`, r.on === sec && r.nodes > 15 && !r.spin, r);
    }

    // acct/about are intentionally small; assert their content instead of size.
    await evalJS(`document.querySelector('#setNav a[data-sec="acct"]').click()`);
    await sleep(800);
    const acct = await evalJS(`(() => ({
      hasForm: !!document.getElementById("pOld") && !!document.getElementById("pSave"),
      user: (document.getElementById("setBody").textContent || "").includes("当前用户"),
    }))()`);
    ok("acct password form", acct.hasForm === true, acct);

    await evalJS(`document.querySelector('#setNav a[data-sec="about"]').click()`);
    await sleep(1400);
    const about = await evalJS(`(() => {
      const t = document.getElementById("setBody").textContent || "";
      return { version: t.includes("版本"), dir: t.includes("数据目录"), stats: t.includes("相机"), len: t.length };
    })()`);
    ok("about shows build + paths", about.version && about.dir && about.stats, about);

    // rec section: disk panel shows real numbers
    await evalJS(`document.querySelector('#setNav a[data-sec="rec"]').click()`);
    await sleep(1200);
    const rec = await evalJS(`(() => {
      const b = document.getElementById("setBody");
      const bigs = [...b.querySelectorAll(".disk-card .big")].map((n) => n.textContent.trim());
      return { bigs, dir: (b.querySelector("#sRecDir") || {}).value || "", hasCheck: !!b.querySelector("#sCheckRec") };
    })()`);
    ok("rec disk panel", rec.bigs.length === 3 && rec.bigs.some((t) => /GB|TB|MB/.test(t)), rec);

    // path checker reports a real verdict
    const pchk = await evalJS(`(async () => {
      const b = document.getElementById("setBody");
      const input = b.querySelector("#sRecDir");
      input.value = "/vol5/1000/kanjia/data/recordings";
      b.querySelector("#sCheckRec").click();
      await new Promise((r) => setTimeout(r, 1800));
      return (b.querySelector("#sDirMsg") || {}).textContent || "";
    })()`);
    ok("path check verdict", /可写|不可用|失败/.test(pchk), pchk);

    // motion: zone grid is 64 cells and toggling updates the counter
    await evalJS(`document.querySelector('#setNav a[data-sec="motion"]').click()`);
    await sleep(1600);
    const zon = await evalJS(`(async () => {
      const cells = document.querySelectorAll("#zGrid > div");
      if (cells.length) cells[3].click();
      await new Promise((r) => setTimeout(r, 200));
      return { cells: cells.length, count: (document.getElementById("zCount") || {}).textContent || "",
               rows: document.querySelectorAll("#ovBody tr").length };
    })()`);
    ok("motion zone grid", zon.cells === 64 && /已排除/.test(zon.count), zon);
    ok("motion per-lens rows", zon.rows >= 1, zon.rows);

    // AI self-test really runs
    await evalJS(`document.querySelector('#setNav a[data-sec="ai"]').click()`);
    await sleep(1500);
    const ait = await evalJS(`(async () => {
      const b = document.getElementById("setBody");
      b.querySelector("#aTest").click();
      for (let i = 0; i < 20; i++) {
        await new Promise((r) => setTimeout(r, 400));
        const msg = (b.querySelector("#aTestMsg") || {}).textContent || "";
        if (/ms|失败/.test(msg)) break;
      }
      const img = b.querySelector("#aTestBox img");
      return { msg: (b.querySelector("#aTestMsg") || {}).textContent || "",
               hasThumb: !!(img && img.naturalWidth > 0),
               rows: b.querySelectorAll("#aTestBox table tbody tr").length,
               cls: b.querySelectorAll("[data-cls]").length };
    })()`);
    ok("ai self-test", /\d+ ms/.test(ait.msg), ait);
    ok("ai self-test thumbnail", ait.hasThumb === true, ait.hasThumb);
    ok("ai class list", ait.cls >= 20, ait.cls);
    const aichk = await evalJS(`document.querySelectorAll("#setBody [data-cls]:checked").length`);
    ok("ai classes pre-checked", aichk >= 1, aichk);

    // invalid value must be rejected with a field message, not silently clamped
    await evalJS(`document.querySelector('#setNav a[data-sec="rec"]').click()`);
    await sleep(900);
    const bad = await evalJS(`(async () => {
      const b = document.getElementById("setBody");
      b.querySelector("#sWater").value = "10";
      b.querySelector("#sSave").click();
      await new Promise((r) => setTimeout(r, 1500));
      return [...document.querySelectorAll("#toasts .toast")].map((t) => t.textContent.trim()).join(" | ");
    })()`);
    ok("invalid setting rejected", /必须在|rejected|50/.test(bad), bad);

    console.log("problems:", problems.length);
    for (const p of problems.slice(0, 12)) console.log("  - " + p);
    console.log("FAILURES:", JSON.stringify(fails));
    ws.close();
  } finally {
    chrome.kill();
  }
  if (fails.length) process.exit(1);
}

main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
