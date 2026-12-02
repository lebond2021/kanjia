// Headless-Chrome check for the in-product Xiaomi QR login modal.
const { spawn } = require("child_process");
const path = require("path");
const os = require("os");

const CHROME = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9319;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, ["--headless=new", "--disable-gpu", "--no-first-run", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-profile2"), "about:blank"], { stdio: "ignore" });
  try {
    let v = null;
    for (let i = 0; i < 60 && !v; i++) {
      try { v = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); } catch (_) { await sleep(250); }
    }
    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { const p = pending.get(m.id); pending.delete(m.id); m.error ? p.rej(new Error(JSON.stringify(m.error))) : p.res(m.result); }
    };
    const send = (method, params = {}) => new Promise((res, rej) => { const n = ++id; pending.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })); });
    const ev = async (expression) => {
      const o = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (o.exceptionDetails) throw new Error(o.exceptionDetails.text);
      return o.result.value;
    };
    await send("Page.enable"); await send("Runtime.enable"); await sleep(1500);

    await ev(`(async () => { const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) }); const d = await r.json();
      localStorage.setItem("kanjia_token", d.token); return "ok"; })()`);
    await ev(`location.reload()`);
    await sleep(2500);

    const out = await ev(`(async () => {
      const b = [...document.querySelectorAll("nav button")].find((x) => x.dataset.tab === "system");
      b.click();
      await new Promise((r) => setTimeout(r, 1500));
      const btn = [...document.querySelectorAll("button")].find((x) => x.textContent.includes("扫码登录"));
      if (!btn) return { error: "no login button" };
      btn.click();
      await new Promise((r) => setTimeout(r, 3000));
      const box = document.getElementById("login-modal");
      const img = document.getElementById("login-qr");
      const st = document.getElementById("login-state");
      return { visible: !!box && !box.classList.contains("hide"), state: st ? st.textContent : "",
               imgSet: !!(img && img.getAttribute("src")), imgW: img ? img.naturalWidth : 0 };
    })()`);
    console.log("modal:", JSON.stringify(out));

    const cancel = await ev(`(async () => { closeXiaomiLogin(); return "cancelled"; })()`);
    console.log("cleanup:", cancel);
    ws.close();
  } finally { chrome.kill(); }
}
main().catch((e) => { console.error("FAIL:", e.message); process.exit(1); });
