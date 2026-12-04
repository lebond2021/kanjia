// Verifies the settings page "运行日志" card: it renders, lists entries, filters by
// level and text, and never throws. ASCII assertions only.
//
// Read-only: this script never saves settings.
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9379);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const child = spawn(CHROME, [
    "--headless=new",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-logs-" + Date.now()),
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

    // The login form is a module listener; if it is not wired yet, submitting it
    // falls back to a native POST and the page reloads. Retry until the token
    // actually lands in localStorage.
    for (let i = 0; i < 5; i++) {
      await evalJs(`(() => {
        const u = document.querySelector("#loginUser"), p = document.querySelector("#loginPass");
        if (!u || !p) return false;
        u.value = "admin"; p.value = ${JSON.stringify(PASS)};
        document.querySelector("#loginForm").dispatchEvent(new Event("submit", { cancelable: true, bubbles: true }));
        return true;
      })()`);
      await sleep(1500);
      const tok = await evalJs(`localStorage.getItem("kanjia_token") || ""`);
      if (tok) break;
    }
    const loggedIn = await evalJs(`!!localStorage.getItem("kanjia_token")`);
    console.log((loggedIn ? "  ok   " : "  FAIL ") + "login through the form");
    if (!loggedIn) throw new Error("still on the login card");

    // Deep-link the maintenance section: the nav is rebuilt asynchronously and a
    // click can land on a node that is about to be replaced.
    await evalJs(`location.hash = "#/settings?sec=maint"`);
    for (let i = 0; i < 10; i++) {
      await sleep(600);
      if (await evalJs(`!!document.querySelector("#lgBody")`)) break;
    }
    await sleep(1200);

    const card = await evalJs(`(() => {
      const b = document.querySelector("#lgBody");
      const card = b ? b.closest(".card") : null;
      return {
        card: !!card,
        hidden: card ? card.classList.contains("hide") : true,
        title: card ? (card.querySelector("h3")?.textContent || "").trim() : "",
        rows: document.querySelectorAll("#lgBody tbody tr").length,
        sum: (document.querySelector("#lgSum")?.textContent || "").trim(),
        level: document.querySelector("#lgLevel")?.value || "",
        levels: [...(document.querySelectorAll("#lgLevel option") || [])].map(o => o.value),
        first: (document.querySelector("#lgBody tbody tr")?.textContent || "").trim().slice(0, 120),
      };
    })()`);

    console.log((card.card && !card.hidden ? "  ok   " : "  FAIL ") + `log card renders - ${card.title}`);
    console.log((card.rows > 0 ? "  ok   " : "  FAIL ") + `entries listed - rows=${card.rows}`);
    console.log((card.sum.length > 0 ? "  ok   " : "  FAIL ") + `summary filled - ${card.sum}`);
    console.log((card.level === "warn" ? "  ok   " : "  FAIL ") + `default level is warn - ${card.level}`);
    console.log((card.levels.includes("error") && card.levels.includes("info") ? "  ok   " : "  FAIL ")
      + `level choices - ${card.levels.join(",")}`);
    console.log((/WARN|INFO|ERROR|DEBUG/.test(card.first) ? "  ok   " : "  FAIL ") + `row shows a level - ${card.first.slice(0, 40)}`);

    // error only: must be a subset of the warn view.
    await evalJs(`(() => { const s = document.querySelector("#lgLevel"); s.value = "error"; s.onchange(); return true; })()`);
    await sleep(1500);
    const errRows = await evalJs(`document.querySelectorAll("#lgBody tbody tr").length`);
    const emptyText = await evalJs(`(document.querySelector("#lgBody .empty")?.textContent || "").trim()`);
    console.log((errRows <= card.rows ? "  ok   " : "  FAIL ") + `error view is a subset - rows=${errRows} empty="${emptyText}"`);

    // text search: q=detections should narrow to the request we just made.
    await evalJs(`(() => {
      const s = document.querySelector("#lgLevel"); s.value = "info";
      document.querySelector("#lgQ").value = "detections";
      document.querySelector("#lgGo").click();
      return true;
    })()`);
    await sleep(1600);
    const hitRows = await evalJs(`document.querySelectorAll("#lgBody tbody tr").length`);
    const hitText = await evalJs(`[...document.querySelectorAll("#lgBody tbody tr")].map(t => t.textContent).join(" ").slice(0, 200)`);
    console.log((hitRows > 0 && /detections/.test(hitText) ? "  ok   " : "  FAIL ")
      + `text search narrows - rows=${hitRows}`);

    // clearing the search restores a fuller list.
    await evalJs(`(() => { document.querySelector("#lgQ").value = ""; document.querySelector("#lgGo").click(); return true; })()`);
    await sleep(1600);
    const backRows = await evalJs(`document.querySelectorAll("#lgBody tbody tr").length`);
    console.log((backRows >= hitRows ? "  ok   " : "  FAIL ") + `clearing search restores - rows=${backRows}`);

    console.log((errors.length === 0 ? "  ok   " : "  FAIL ") + `no page errors - ${errors.length}`);
    if (errors.length) console.log(errors.slice(0, 3).join("\n"));
  } finally {
    child.kill();
  }
}

main().then(() => process.exit(0)).catch((e) => { console.error("FAIL " + e.message); process.exit(1); });
