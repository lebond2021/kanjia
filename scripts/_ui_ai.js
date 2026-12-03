// Verifies the AI card's new controls: the execution-provider select and the
// thread count. ASCII assertions only.
//
// This script does not save: changing the provider restarts the daemon and
// briefly drops every camera, so the mutation path lives in
// scripts/_ai_ep_check.py, which asserts persistence and the CPU fallback.
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9368);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const child = spawn(CHROME, [
    "--headless=new",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ai-" + Date.now()),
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
    const loggedIn = await evalJs(`!!document.querySelector("#app .tabs, #app .topbar")`);
    console.log((loggedIn ? "  ok   " : "  FAIL ") + "login through the form");
    if (!loggedIn) throw new Error("still on the login card");

    await evalJs(`location.hash = "#/settings?sec=ai"`);
    await sleep(2200);
    await evalJs(`(() => { const a = document.querySelector('#setNav [data-sec="ai"]'); if (a) a.click(); return true; })()`);
    await sleep(1200);

    const ui = await evalJs(`(() => {
      const sel = document.querySelector("#aProv");
      const thr = document.querySelector("#aThr");
      return {
        select: !!sel,
        value: sel ? sel.value : "",
        options: sel ? [...sel.options].map(o => o.value) : [],
        threads: thr ? thr.value : "",
        hint: ((document.querySelector("#aProv")?.closest(".set-field"))?.textContent || "").trim().slice(0, 80),
      };
    })()`);

    const cfg = await evalJs(`(async () => {
      const r = await fetch("/api/settings", { headers: { Authorization: "Bearer " + (localStorage.getItem("kanjia_token") || "") } });
      return await r.json();
    })()`);
    const ai = await evalJs(`(async () => {
      const r = await fetch("/api/ai/status", { headers: { Authorization: "Bearer " + (localStorage.getItem("kanjia_token") || "") } });
      return await r.json();
    })()`);

    console.log((ui.select ? "  ok   " : "  FAIL ") + "provider select renders");
    console.log((ui.options.includes("cpu") && ui.options.includes("openvino") ? "  ok   " : "  FAIL ")
      + `provider offers both backends - ${ui.options.join(",")}`);
    console.log((ui.value === (cfg.ai_provider || "cpu") ? "  ok   " : "  FAIL ")
      + `select matches config - ${ui.value}`);
    console.log((ui.threads !== "" ? "  ok   " : "  FAIL ") + `threads field renders - ${ui.threads}`);
    console.log((String(ai.threads) === String(ui.threads) ? "  ok   " : "  FAIL ")
      + `threads field matches runtime - ui=${ui.threads} ai=${ai.threads}`);
    console.log((ai.provider === "cpu" || ai.provider === "openvino" ? "  ok   " : "  FAIL ")
      + `runtime reports a real provider - ${ai.provider}`);
    console.log((ui.hint.includes("OpenVINO") ? "  ok   " : "  FAIL ") + "fallback is explained next to the field");
    console.log((errors.length === 0 ? "  ok   " : "  FAIL ") + `no page errors - ${errors.length}`);
  } finally {
    child.kill();
  }
}

main().then(() => process.exit(0)).catch((e) => { console.error("FAIL " + e.message); process.exit(1); });
