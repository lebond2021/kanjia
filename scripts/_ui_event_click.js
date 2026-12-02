// Regression: clicking an event card must open the detail modal (it used to throw
// "Cannot set properties of null (setting 'innerHTML')" because m.foot was null).
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9351;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, ["--headless=new", "--disable-gpu", "--no-first-run", "--incognito",
    "--autoplay-policy=no-user-gesture-required", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-evclick-" + Date.now()), "about:blank"], { stdio: "ignore" });
  const problems = [];
  const fails = [];
  const ok = (n, c, d) => { console.log((c ? "ok   " : "FAIL ") + n + (d === undefined ? "" : "  " + JSON.stringify(d))); if (!c) fails.push(n); };
  try {
    let v = null;
    for (let i = 0; i < 80; i++) { try { v = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; } catch (_) { await sleep(250); } }
    const t = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(t.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0;
    const pend = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pend.has(m.id)) { const p = pend.get(m.id); pend.delete(m.id); m.error ? p.rej(new Error(JSON.stringify(m.error))) : p.res(m.result); return; }
      if (m.method === "Runtime.exceptionThrown") {
        const d = m.params.exceptionDetails;
        problems.push((d.exception && (d.exception.description || d.exception.value)) || d.text);
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const n = ++id; pend.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })); });
    const evalJS = async (expression) => {
      const o = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (o.exceptionDetails) throw new Error(o.exceptionDetails.text);
      return o.result.value;
    };
    await send("Page.enable"); await send("Runtime.enable");
    await sleep(1000);
    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      localStorage.setItem("kanjia_token", (await r.json()).token);
    })()`);
    await evalJS(`location.href = ${JSON.stringify(APP)}`);
    await sleep(2000);
    await evalJS(`location.hash = "#/events"`);
    await sleep(2600);

    const before = await evalJS(`document.querySelectorAll("#evGrid .ev-card").length`);
    ok("cards rendered", before > 0, before);

    // click the thumbnail itself (what the user did)
    await evalJS(`document.querySelector("#evGrid .ev-card img").click()`);
    await sleep(2500);
    const after = await evalJS(`(() => {
      const m = document.querySelector("#modalHost .modal");
      if (!m) return { modal: false };
      const foot = m.querySelector(".modal-foot");
      return {
        modal: true,
        bodyNodes: m.querySelector(".modal-body").querySelectorAll("*").length,
        footButtons: foot ? foot.querySelectorAll("button").length : -1,
        footText: foot ? foot.textContent.replace(/\\s+/g, " ").trim() : "",
        hasClip: !!m.querySelector("#evClip"),
        hasThumb: !!m.querySelector("img"),
        title: (m.querySelector(".modal-head b") || {}).textContent || "",
      };
    })()`);
    ok("detail modal opens", after.modal === true, after);
    ok("footer buttons present", after.footButtons >= 3, after.footButtons);
    ok("footer labels", /标记|回放|删除/.test(after.footText || ""), after.footText);
    ok("no exception", problems.length === 0, problems.slice(0, 3));

    // also make sure each footer action is wired (click 跳转回放 closes modal + navigates)
    const jumped = await evalJS(`(async () => {
      const btn = [...document.querySelectorAll("#modalHost .modal-foot button")].find((b) => b.textContent.includes("跳转"));
      if (!btn) return "no jump button";
      btn.click();
      await new Promise((r) => setTimeout(r, 2600));
      const dateEl = document.getElementById("pbDate");
      return {
        hash: location.hash,
        modal: !!document.querySelector("#modalHost .modal"),
        day: dateEl ? dateEl.value : null,
        rows: document.querySelectorAll("#pbList tbody tr").length,
      };
    })()`);
    ok("jump to playback works", typeof jumped === "object" && jumped.hash.startsWith("#/playback"), jumped);
    ok("day is zero-padded", typeof jumped === "object" && /^\d{4}-\d{2}-\d{2}$/.test(jumped.day || ""), jumped && jumped.day);
    ok("playback list populated", typeof jumped === "object" && jumped.rows > 0, jumped && jumped.rows);
    ok("no exception after jump", problems.length === 0, problems.slice(0, 3));

    console.log("FAILURES:", JSON.stringify(fails));
    ws.close();
  } finally { chrome.kill(); }
  if (fails.length) process.exit(1);
}
main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
