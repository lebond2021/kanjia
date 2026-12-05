// Checks the enrolment picker's sort control.
//   KANJIA_PASS=... node scripts/_ui_facesort.js
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9386);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let pass = 0;
let fail = 0;
function check(name, ok, detail) {
  if (ok) { pass++; console.log("PASS " + name + (detail ? " - " + detail : "")); }
  else { fail++; console.log("FAIL " + name + (detail ? " - " + detail : "")); }
}

async function main() {
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-facesort-" + Date.now()),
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
      return r.result?.result?.value;
    };
    await send("Page.enable"); await send("Runtime.enable");
    await send("Page.navigate", { url: `${BASE}/` });
    await sleep(2000);
    for (let i = 0; i < 5; i++) {
      await evalJs(`(() => { const u=document.querySelector("#loginUser"),p=document.querySelector("#loginPass");
        if(!u||!p) return false; u.value="admin"; p.value=${JSON.stringify(PASS)};
        document.querySelector("#loginForm").dispatchEvent(new Event("submit",{cancelable:true,bubbles:true})); return true; })()`);
      await sleep(1500);
      if (await evalJs(`localStorage.getItem("kanjia_token")||""`)) break;
    }
    check("logged in", !!(await evalJs(`localStorage.getItem("kanjia_token")||""`)));

    await evalJs(`location.hash = "#/settings?sec=face"`);
    for (let i = 0; i < 14; i++) {
      await sleep(600);
      if (await evalJs(`!!document.querySelector("[data-face-add]")`)) break;
    }
    await evalJs(`(() => { const b=document.querySelector("[data-face-add]"); if(b) b.click(); return true; })()`);
    for (let i = 0; i < 20; i++) {
      await sleep(500);
      if (await evalJs(`!!document.querySelector("#fpSort")`)) break;
    }
    check("picker opened", !!(await evalJs(`!!document.querySelector("#fpSort")`)));

    const opts = await evalJs(`Array.from(document.querySelectorAll("#fpSort option")).map(o=>o.value).join(",")`);
    check("three orders offered", opts === "recent,quality,score", opts);

    // Wait for the first list to land.
    let items = 0;
    for (let i = 0; i < 20; i++) {
      await sleep(400);
      items = await evalJs(`document.querySelectorAll("#fpGrid .face-item").length`) || 0;
      if (items > 0) break;
    }
    check("candidates rendered", items > 0, items + " items");

    const before = await evalJs(`Array.from(document.querySelectorAll("#fpGrid .face-item")).map(e=>e.dataset.cid).join(",")`);
    await evalJs(`(() => { const s=document.querySelector("#fpSort"); s.value="quality";
      s.dispatchEvent(new Event("change",{bubbles:true})); return true; })()`);
    await sleep(1800);
    const after = await evalJs(`Array.from(document.querySelectorAll("#fpGrid .face-item")).map(e=>e.dataset.cid).join(",")`);
    check("list reloaded on sort change", after.length > 0, after.slice(0, 40));

    const asked = await evalJs(`performance.getEntriesByType("resource").filter(e=>e.name.indexOf("/api/faces/candidates?")>=0).map(e=>e.name).join(" | ")`);
    check("request carried sort=quality", /sort=quality/.test(asked || ""), (asked || "").slice(0, 120));

    const errs = await evalJs(`(window.__errs||[]).length`);
    check("no page errors", !errs, String(errs || 0));
    console.log(`\n${pass} passed, ${fail} failed`);
  } finally { child.kill(); }
}
main().then(() => process.exit(fail ? 1 : 0)).catch((e) => { console.error("FAIL " + e.message); process.exit(1); });
