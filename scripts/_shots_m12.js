// Screenshots for M12: settings → 共享与接入 / 备份与诊断, plus the share viewer
// at desktop and phone widths. Creates a throwaway board and deletes it after.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const OUT = path.resolve(__dirname, "..", "runs", "m12");
const PORT = 9340;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  fs.mkdirSync(OUT, { recursive: true });
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m12s-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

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
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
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
    const shot = async (name) => {
      const { data } = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
      const f = path.join(OUT, name);
      fs.writeFileSync(f, Buffer.from(data, "base64"));
      console.log("saved", name, fs.statSync(f).size);
    };
    const resize = (w) => send("Emulation.setDeviceMetricsOverride", {
      width: w, height: 900, deviceScaleFactor: w <= 390 ? 2 : 1, mobile: w <= 390,
    });

    await send("Page.enable");
    await send("Runtime.enable");
    await resize(1440);
    await sleep(800);

    const tok = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const j = await r.json();
      localStorage.setItem("kanjia_token", j.token);
      return j.token;
    })()`);
    if (!tok) throw new Error("login failed");
    // The shell decides logged-in state on boot; a hash change alone would leave
    // the login card up, so reload once with the token already in storage.
    await evalJS(`location.reload(); "reloading"`);
    await sleep(3200);
    await evalJS(`location.hash = "#/settings"; 1`);
    await sleep(1800);

    // A throwaway board so the table is not empty in the screenshot.
    const board = await evalJS(`(async () => {
      const t = localStorage.getItem("kanjia_token");
      const lens = (await (await fetch("/api/cameras")).json()).cameras.flatMap((c) => c.lenses || []);
      const r = await fetch("/api/boards", { method: "POST", headers: { "Content-Type": "application/json", Authorization: "Bearer " + t },
        body: JSON.stringify({ name: "客厅看板", layout: "grid", lenses: lens.slice(0, 2).map((l) => l.id), show_events: true, expire_days: 30 }) });
      return r.ok ? await r.json() : null;
    })()`);

    const click = (sec) => evalJS(`(async () => {
      for (let i = 0; i < 60; i++) {
        const el = document.querySelector('[data-sec="' + ${JSON.stringify(sec)} + '"]');
        if (el) { el.click(); return true; }
        await new Promise((r) => setTimeout(r, 150));
      }
      throw new Error("no nav item " + ${JSON.stringify(sec)});
    })()`);

    await click("share");
    await sleep(1200);
    await shot("settings-share.png");

    await click("maint");
    await sleep(900);
    await shot("settings-maint.png");

    if (board && board.url) {
      await resize(1440);
      await evalJS(`location.href = ${JSON.stringify(board.url)}`);
      await sleep(6000);
      await shot("share-desktop.png");
      await resize(390);
      await sleep(3000);
      await shot("share-phone.png");
    }

    if (board && board.board && board.board.id) {
      const t = await evalJS(`localStorage.getItem("kanjia_token")`);
      await evalJS(`fetch("/api/boards/${board.board.id}", { method: "DELETE", headers: { Authorization: "Bearer " + ${JSON.stringify(t)} } })`);
      console.log("board deleted");
    }
  } finally {
    if (ws) try { ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error("shots failed:", e.message); process.exit(1); });
