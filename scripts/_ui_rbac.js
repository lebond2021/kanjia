// Verifies the account-management card in the browser: it renders for an admin,
// adding a viewer through the form creates the row, changing the role sticks,
// and the two-click delete removes it again. ASCII assertions only.
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9366);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const NEWUSER = "ui_viewer";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let passed = 0;

async function main() {
  const child = spawn(CHROME, [
    "--headless=new",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-rbac-" + Date.now()),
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
    const waitSel = async (sel, tries = 60) => {
      for (let i = 0; i < tries; i++) {
        if (await evalJs(`!!document.querySelector(${JSON.stringify(sel)})`)) return true;
        await sleep(250);
      }
      return false;
    };
    const check = (name, cond, detail = "") => {
      console.log((cond ? "  ok   " : "  FAIL ") + name + (detail ? " - " + detail : ""));
      if (cond) passed++;
      else throw new Error("failed: " + name);
    };
    // Same-origin fetch with the session cookie the form login installed.
    const apiGet = (p) => evalJs(`fetch(${JSON.stringify(p)}, {credentials: "same-origin"}).then(r => r.json())`);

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
    check("login through the form", await evalJs(`!!document.querySelector("#app .page-head, #app .topbar, #app .ev-grid, #app .tabs")`));

    // Leftovers from an interrupted run would make the row counts ambiguous.
    const before = await apiGet("/api/users");
    for (const u of before.users || []) {
      if (u.username === NEWUSER) {
        await evalJs(`fetch("/api/users/" + encodeURIComponent(${JSON.stringify(u.id)}), {method: "DELETE", credentials: "same-origin"}).then(r => r.status)`);
      }
    }
    const startCount = ((await apiGet("/api/users")).users || []).length;

    await evalJs(`location.hash = "#/settings?sec=acct"`);
    await sleep(1800);
    await evalJs(`(() => { const a = document.querySelector('#setNav [data-sec="acct"]'); if (a) a.click(); return true; })()`);
    await waitSel("#usCard");
    await waitSel("#usBody table");

    check("account card renders", await evalJs(`!!document.querySelector("#usCard") && !document.querySelector("#usCard").classList.contains("hide")`));
    const rows = await evalJs(`document.querySelectorAll("#usBody tbody tr").length`);
    check("one row per account", rows === startCount, `rows=${rows} api=${startCount}`);
    check("each row offers a role", await evalJs(`document.querySelectorAll("#usBody [data-role]").length`) === rows);
    check("the add form renders", await evalJs(`!!document.querySelector("#usName") && !!document.querySelector("#usPass") && !!document.querySelector("#usAdd")`));

    // Add a viewer through the form.
    await evalJs(`(() => {
      document.querySelector("#usName").value = ${JSON.stringify(NEWUSER)};
      document.querySelector("#usPass").value = "ui-viewer-1234";
      document.querySelector("#usRole").value = "viewer";
      document.querySelector("#usAdd").click();
      return true;
    })()`);
    let added = false;
    for (let i = 0; i < 40; i++) {
      await sleep(250);
      const n = await evalJs(`document.querySelectorAll("#usBody tbody tr").length`);
      if (n === startCount + 1) { added = true; break; }
    }
    check("the form adds an account", added, `rows=${await evalJs(`document.querySelectorAll("#usBody tbody tr").length`)}`);

    const after = await apiGet("/api/users");
    const created = (after.users || []).find((u) => u.username === NEWUSER);
    check("the account exists with the viewer role", !!created && created.role === "viewer", created ? created.role : "missing");

    // Promote it and make sure the change reached the API.
    await evalJs(`(() => {
      const sel = document.querySelector('#usBody [data-role="' + ${JSON.stringify(created ? created.id : "")} + '"]');
      if (!sel) return false;
      sel.value = "admin";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
      return true;
    })()`);
    let promoted = false;
    for (let i = 0; i < 40; i++) {
      await sleep(250);
      const d = await apiGet("/api/users");
      const u = (d.users || []).find((x) => x.username === NEWUSER);
      if (u && u.role === "admin") { promoted = true; break; }
    }
    check("changing the role reaches the API", promoted);

    // The last-admin guard is an API-level rule and is covered by
    // scripts/_rbac_check.py; here the promoted account means two admins exist,
    // so attempting it would be a legal demotion.

    // Delete with the two-click confirm.
    const del = async () => evalJs(`(() => {
      const b = document.querySelector('#usBody [data-del="' + ${JSON.stringify(created ? created.id : "")} + '"]');
      if (!b) return false;
      b.click();
      return true;
    })()`);
    await del();
    await sleep(700);
    const label = await evalJs(`(() => {
      const b = document.querySelector('#usBody [data-del="' + ${JSON.stringify(created ? created.id : "")} + '"]');
      return b ? b.textContent.trim() : "";
    })()`);
    check("delete asks for a second click", label.indexOf("确认") === 0, `label=${label}`);
    await del();
    let gone = false;
    for (let i = 0; i < 40; i++) {
      await sleep(250);
      const n = await evalJs(`document.querySelectorAll("#usBody tbody tr").length`);
      if (n === startCount) { gone = true; break; }
    }
    check("the second click deletes the account", gone);
    const final = await apiGet("/api/users");
    check("the API agrees", !(final.users || []).some((u) => u.username === NEWUSER), `count=${(final.users || []).length}`);

    check("no page errors", errors.length === 0, errors.join(" | "));
    console.log("  " + passed + " checks passed");
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error("FAILED: " + e.message); process.exit(1); });
