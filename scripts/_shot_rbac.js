// Screenshot of the account card with two accounts, then cleans up.
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9367);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const OUT = process.env.OUT || "runs/rbac/users-card.png";
const DEMO = "grandma";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(path.dirname(OUT), { recursive: true });
  const child = spawn(CHROME, [
    "--headless=new",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-shotrbac-" + Date.now()),
    "--no-first-run",
    "--window-size=1440,1100",
    "about:blank",
  ], { stdio: "ignore" });

  try {
    await sleep(2500);
    const list = await (await fetch(`${CDP}/json/list`)).json();
    const page = list.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (!page) throw new Error("no page target");
    const ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0;
    const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
    };
    const send = (method, params = {}) => new Promise((res) => {
      const mid = ++id;
      pending.set(mid, res);
      ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJs = async (expr) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.result?.exceptionDetails) throw new Error(r.result.exceptionDetails.text);
      return r.result?.result?.value;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Page.navigate", { url: `${BASE}/` });
    await sleep(2000);
    await evalJs(`(() => {
      const u = document.querySelector("#loginUser"), p = document.querySelector("#loginPass");
      u.value = "admin"; p.value = ${JSON.stringify(PASS)};
      document.querySelector("#loginForm").dispatchEvent(new Event("submit", { cancelable: true, bubbles: true }));
      return true;
    })()`);
    await sleep(2500);

    // Make a second account so the table shows a real role picker.
    const made = await evalJs(`fetch("/api/users", {
      method: "POST", credentials: "same-origin",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({username: ${JSON.stringify(DEMO)}, password: "demo-pass-1234", role: "viewer"})
    }).then(r => r.json()).then(d => (d.user || {}).id || "")`);

    await evalJs(`location.hash = "#/settings?sec=acct"`);
    await sleep(1800);
    await evalJs(`(() => { const a = document.querySelector('#setNav [data-sec="acct"]'); if (a) a.click(); return true; })()`);
    for (let i = 0; i < 40; i++) {
      await sleep(250);
      if (await evalJs(`document.querySelectorAll("#usBody tbody tr").length >= 2`)) break;
    }
    await evalJs(`document.querySelector("#usCard").scrollIntoView({ block: "center" })`);
    await sleep(600);

    const shot = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    fs.writeFileSync(OUT, Buffer.from(shot.result.data, "base64"));
    console.log("wrote " + OUT + " (" + fs.statSync(OUT).size + " B)");

    if (made) {
      const st = await evalJs(`fetch("/api/users/" + encodeURIComponent(${JSON.stringify(made)}), {method: "DELETE", credentials: "same-origin"}).then(r => r.status)`);
      console.log("cleanup status " + st);
    }
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error("FAILED: " + e.message); process.exit(1); });
