// Verifies the P0 surface in the browser: the runtime-alert card, the TOTP
// card, the device list, and the ntfy/Telegram fields. ASCII assertions only,
// so an editor round-trip cannot corrupt the expected strings.
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9357);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const child = spawn(CHROME, [
    "--headless=new",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-p0-" + Date.now()),
    "--no-first-run",
    "--window-size=1440,1000",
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
    const errors = [];
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
      if (m.method === "Runtime.exceptionThrown") {
        errors.push(m.params?.exceptionDetails?.exception?.description || "exception");
      }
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

    // The settings view paints its nav immediately, but boot has to finish the
    // auth check first. Poll instead of guessing a sleep: a cold Chrome plus a
    // busy server can take a few seconds.
    const waitSel = async (sel, tries = 60) => {
      for (let i = 0; i < tries; i++) {
        if (await evalJS(`!!document.querySelector(${JSON.stringify(sel)})`)) return true;
        await sleep(250);
      }
      return false;
    };


    await send("Page.enable");
    await send("Runtime.enable");
    await send("Page.navigate", { url: `${BASE}/` });
    await sleep(2000);

    // Log in through the form so the app gets a real session cookie.
    await evalJs(`(() => {
      const u = document.querySelector("#loginUser"), p = document.querySelector("#loginPass");
      u.value = "admin"; p.value = ${JSON.stringify(PASS)};
      document.querySelector("#loginForm").dispatchEvent(new Event("submit", { cancelable: true, bubbles: true }));
      return true;
    })()`);
    await sleep(2500);
    const loggedIn = await evalJs(`!!document.querySelector("#app .page-head, #app .topbar, #app .ev-grid, #app .tabs")`);
    console.log((loggedIn ? "  ok   " : "  FAIL ") + "login through the form");
    if (!loggedIn) throw new Error("still on the login card");

    const go = async (sec, ms = 1600) => {
      await evalJs(`location.hash = "#/settings?sec=${sec}"`);
      await sleep(ms);
      await evalJs(`(() => { const a = document.querySelector('#setNav [data-sec="${sec}"]'); if (a) a.click(); return true; })()`);
      await sleep(900);
    };

    // ---- 备份与诊断: the runtime alert card -------------------------------
    await go("maint", 2200);
    const al = await evalJs(`(() => {
      const body = document.querySelector("#alBody");
      const btn = document.querySelector("#alRefresh");
      return {
        card: !!document.querySelector("#alRefresh"),
        body: !!body,
        summary: (document.querySelector("#alSummary")?.textContent || "").trim(),
        rows: body ? body.querySelectorAll("tr").length : -1,
        empty: (body?.textContent || "").trim().slice(0, 40),
      };
    })()`);
    console.log((al.card ? "  ok   " : "  FAIL ") + "runtime alert card renders");
    console.log((al.body ? "  ok   " : "  FAIL ") + `alert body renders - rows=${al.rows}`);
    console.log((al.summary ? "  ok   " : "  FAIL ") + `alert summary filled - ${JSON.stringify(al.summary)}`);

    // Refresh must repaint without throwing.
    await evalJs(`document.querySelector("#alRefresh").click()`);
    await sleep(1500);
    const al2 = await evalJs(`(() => ({ rows: document.querySelectorAll("#alBody tr").length, txt: (document.querySelector("#alSummary")?.textContent||"").trim() }))()`);
    console.log((al2.txt ? "  ok   " : "  FAIL ") + `alert refresh repaints - rows=${al2.rows}`);

    // ---- 账号与安全: TOTP card + device list ------------------------------
    await go("acct", 2200);
    const acct = await evalJs(`(() => {
      const tf = document.querySelector("#tfBody"), ss = document.querySelector("#ssBody");
      return {
        card: !!tf,
        on: !!document.querySelector("#tfOn"),
        off: !!document.querySelector("#tfOff"),
        text: (tf?.textContent || "").slice(0, 60),
        sessions: ss ? ss.querySelectorAll("tr").length : -1,
        revoke: document.querySelectorAll("[data-revoke]").length,
        pwd: !!document.querySelector("#pSave"),
      };
    })()`);
    console.log((acct.card ? "  ok   " : "  FAIL ") + "totp card renders");
    console.log((acct.on || acct.off ? "  ok   " : "  FAIL ") + `totp offers an action - on=${acct.on} off=${acct.off}`);
    console.log((acct.sessions >= 1 ? "  ok   " : "  FAIL ") + `device list renders - rows=${acct.sessions}`);
    console.log((acct.revoke >= 1 ? "  ok   " : "  FAIL ") + `device rows carry a revoke button - ${acct.revoke}`);

    // ---- 通知与 MQTT: ntfy / Telegram fields ------------------------------
    await go("hook", 2000);
    const hook = await evalJs(`(() => ({
      ntfy: !!document.querySelector("#fNtfy"),
      ntfyTok: !!document.querySelector("#fNtfyTok"),
      tgTok: !!document.querySelector("#fTgTok"),
      tgChat: !!document.querySelector("#fTgChat"),
      save: !!document.querySelector("#hSave"),
    }))()`);
    console.log((hook.ntfy && hook.ntfyTok ? "  ok   " : "  FAIL ") + "ntfy fields render");
    console.log((hook.tgTok && hook.tgChat ? "  ok   " : "  FAIL ") + "telegram fields render");
    console.log((hook.save ? "  ok   " : "  FAIL ") + "notification save button present");

    console.log((errors.length === 0 ? "  ok   " : "  FAIL ") + `no page errors - ${errors.length}`);
    if (errors.length) console.log("    " + errors.slice(0, 3).join(" | "));
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error("FAILED:", e.message); process.exit(1); });
