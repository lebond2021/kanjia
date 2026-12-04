// Screenshot of the settings page "运行日志" card.
//   OUT=runs/logs/settings-logs.png node scripts/_shot_logs.js
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9382);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.OUT || "runs/logs/settings-logs.png";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shot-logs-" + Date.now()),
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
    await evalJs(`location.hash = "#/settings?sec=maint"`);
    for (let i = 0; i < 12; i++) {
      await sleep(600);
      if (await evalJs(`!!document.querySelector("#lgBody tbody tr")`)) break;
    }
    // Show more than the warn level so the shot has substance.
    await evalJs(`(() => { const s=document.querySelector("#lgLevel"); if(s){s.value="info"; s.onchange();} return true; })()`);
    await sleep(1800);
    await evalJs(`(() => { const b=document.querySelector("#lgBody"); const c=b && b.closest(".card");
      if (c) c.scrollIntoView({block:"start"}); return true; })()`);
    await sleep(900);
    const shot = await send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
    console.log("saved", OUT, fs.statSync(OUT).size, "bytes");
  } finally { child.kill(); }
}
main().then(() => process.exit(0)).catch((e) => { console.error("FAIL " + e.message); process.exit(1); });
