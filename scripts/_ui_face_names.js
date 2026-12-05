// Checks that a recognised name shows up on the event card, in the detail
// dialog title, and as a working person filter.
//   KANJIA_PASS=... node scripts/_ui_face_names.js
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9387);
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-facenames-" + Date.now()),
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
    const errors = [];
    await send("Log.enable");
    ws.addEventListener("message", (ev) => {
      const m = JSON.parse(ev.data);
      if (m.method === "Log.entryAdded" && m.params.entry.level === "error") errors.push(m.params.entry.text);
    });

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

    // A week of events is plenty: the named one is recent.
    await evalJs(`location.hash = "#/events?range=7d"`);
    for (let i = 0; i < 20; i++) {
      await sleep(700);
      if (await evalJs(`document.querySelectorAll("#evGrid .ev-card").length > 0`)) break;
    }
    const cards = await evalJs(`document.querySelectorAll("#evGrid .ev-card").length`);
    check("events rendered", cards > 0, cards + " cards");

    const dropdown = await evalJs(`(() => {
      const sel = document.querySelector("#evPerson");
      if (!sel) return null;
      return [...sel.options].map((o) => o.value + "|" + o.textContent.trim());
    })()`);
    check("person dropdown exists", Array.isArray(dropdown) && dropdown.length > 1, JSON.stringify(dropdown));

    // Pick the first real person from the dropdown and confirm the list narrows.
    const before = await evalJs(`document.querySelector("#evCount").textContent`);
    const ok = await evalJs(`(() => {
      const sel = document.querySelector("#evPerson");
      if (!sel || sel.options.length < 2) return false;
      sel.selectedIndex = 1;
      sel.dispatchEvent(new Event("change", { bubbles: true }));
      return true;
    })()`);
    check("dropdown change dispatched", ok === true);
    await sleep(2000);
    const chip = await evalJs(`(() => { const c=document.querySelector("#evPersonChip");
      return c ? (!c.classList.contains("hide")) + "|" + document.querySelector("#evPersonName").textContent : "none"; })()`);
    check("chip shows the picked person", String(chip).startsWith("true|") && chip.split("|")[1], String(chip));
    const after = await evalJs(`document.querySelector("#evCount").textContent`);
    check("list reloaded for the person", before !== after, `${before} -> ${after}`);

    // The filtered list is exactly this person's events, so every card must carry
    // the name inline with the type - that is the whole point of the feature.
    const named = await evalJs(`(() => {
      const rows = [...document.querySelectorAll("#evGrid .ev-type .ev-face-btn")];
      return rows.map((b) => b.textContent.trim() + ":" + b.closest(".ev-card").dataset.id);
    })()`);
    check("card carries the name on the type line", Array.isArray(named) && named.length > 0, JSON.stringify(named));

    // Open the first card and read the dialog title.
    const detail = await evalJs(`(async () => {
      const card = document.querySelector("#evGrid .ev-card");
      if (!card) return null;
      card.click();
      for (let i = 0; i < 20; i++) {
        await new Promise((r) => setTimeout(r, 400));
        const t = document.querySelector(".modal-head b");
        if (t && t.textContent && t.textContent !== "\u4e8b\u4ef6") return t.textContent;
      }
      return document.querySelector(".modal-head b")?.textContent || "";
    })()`);
    check("dialog title names the person", typeof detail === "string" && detail.includes("\u51fa\u73b0\u5728"), String(detail));

    check("no page errors", errors.length === 0, errors.slice(0, 2).join(" | "));
  } finally {
    child.kill();
  }
  console.log(`\n${pass} passed, ${fail} failed`);
  process.exit(fail ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
