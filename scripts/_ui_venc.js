// UI check: Settings -> Playback & streams -> the "effective encoder" line.
// ASCII-only assertions (the page copy is Chinese and an earlier round proved
// that literals in this file get corrupted by editor round-trips).
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9355;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-venc-" + Date.now()),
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
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + " " + expr.slice(0, 60));
      return r.result.value;
    };

    await send("Page.navigate", { url: APP });
    await sleep(1600);
    await evalJs(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const j = await r.json();
      if (!j.token) throw new Error("login failed");
      localStorage.setItem("kanjia_token", j.token);
      return j.token.length;
    })()`);

    await evalJs(`location.hash = "#/settings"; location.reload(); "go"`);
    await sleep(2500);
    await evalJs(`document.querySelector('#setNav [data-sec="stream"]').click(); "clicked"`);
    await sleep(2000);

    const now = await evalJs(`(() => {
      const n = document.getElementById("vEncNow");
      const sel = document.getElementById("vEncoder");
      if (!n) return { ok: false };
      const small = n.closest("small");
      return {
        ok: true,
        text: n.textContent.trim(),
        full: small ? small.textContent.trim() : "",
        configured: sel ? sel.value : "",
      };
    })()`);
    check("effective encoder line renders", now.ok, JSON.stringify(now));
    check("effective encoder is the GPU path", now.ok && /vaapi/i.test(now.text), now.text);
    check("no probe failure text", now.ok && now.full.indexOf("\\u5931\\u8d25") < 0, now.full.slice(0, 80));
    check("configured encoder still auto", now.configured === "auto", now.configured);
    check("no page errors", errors.length === 0, errors.slice(0, 2).join(" | "));

    const shot = `runs/venc/settings-stream.png`;
    fs.mkdirSync(path.dirname(shot), { recursive: true });
    const png = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    fs.writeFileSync(shot, Buffer.from(png.data, "base64"));
    console.log("screenshot:", shot, fs.statSync(shot).size, "bytes");

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `\n${failed.length} FAILED` : "\nall encoder UI checks passed");
    return failed.length ? 1 : 0;
  } finally {
    try { ws && ws.close(); } catch {}
    try { chrome.kill(); } catch {}
  }
}

main().then((code) => process.exit(code)).catch((e) => {
  console.error("error:", e.message);
  process.exit(2);
});
