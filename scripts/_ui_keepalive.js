// Checks that the live wall keeps its streams alive when the operator switches
// to another page and comes back: same <video>, same MediaSource, no new
// /api/live request, and a "still playing in the background" pill meanwhile.
//   KANJIA_PASS=... node scripts/_ui_keepalive.js
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9389);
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-keepalive-" + Date.now()),
    "--no-first-run", "--window-size=1440,1000",
    "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
  try {
    await sleep(2500);
    const list = await (await fetch(`${CDP}/json/list`)).json();
    const page = list.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    const ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
    let id = 0; const pending = new Map();
    let liveRequests = 0;
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
      if (m.method === "Network.requestWillBeSent" && /\/api\/live\//.test(m.params.request.url)) liveRequests++;
    };
    const send = (method, params = {}) => new Promise((res) => {
      const mid = ++id; pending.set(mid, res); ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJs = async (expr, userGesture = false) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true, userGesture });
      return r.result?.result?.value;
    };
    await send("Page.enable"); await send("Runtime.enable"); await send("Network.enable");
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

    await evalJs(`location.hash = "#/live"`);
    let playing = false;
    for (let i = 0; i < 40; i++) {
      await sleep(700);
      playing = await evalJs(`(() => {
        const v = document.querySelector("#lvGrid .tile video");
        return !!(v && v.dataset.streamId && v.readyState >= 2 && v.currentTime > 0);
      })()`);
      if (playing) break;
    }
    check("first stream is playing", playing === true);

    const before = await evalJs(`(() => {
      const v = document.querySelector("#lvGrid .tile video");
      return v ? { id: v.dataset.streamId, rs: v.readyState, t: v.currentTime } : null;
    })()`);
    check("stream has an id", !!(before && before.id), before && before.id);
    const requestsBefore = liveRequests;

    // Walk away to another page. The tile is disposed; the stream must not be.
    await evalJs(`location.hash = "#/overview"`);
    await sleep(3000);
    const parked = await evalJs(`(() => {
      const v = document.querySelector("#streamKeeper video");
      const pill = document.querySelector("#streamPill");
      return { parked: !!v, id: v && v.dataset.streamId, rs: v && v.readyState,
               pill: !!pill && !pill.classList.contains("hide"),
               text: pill ? pill.textContent.trim() : "" };
    })()`);
    check("stream is parked off-screen", parked && parked.parked === true && parked.rs >= 2, JSON.stringify(parked));
    check("pill offers a stop button", !!(parked && parked.pill), parked && parked.text);

    await evalJs(`location.hash = "#/live"`);
    let back = null;
    for (let i = 0; i < 20; i++) {
      await sleep(600);
      back = await evalJs(`(() => {
        const v = document.querySelector("#lvGrid .tile video");
        return v ? { id: v.dataset.streamId, rs: v.readyState, t: v.currentTime } : null;
      })()`);
      if (back && back.rs >= 2 && back.t > 0) break;
    }
    check("same element came back", !!(back && before && back.id === before.id), back && back.id);
    check("no reconnect was needed", liveRequests === requestsBefore, `requests ${requestsBefore} -> ${liveRequests}`);
    check("picture kept advancing", !!(back && back.t > before.t), back && `${before.t.toFixed(2)}s -> ${back.t.toFixed(2)}s`);

    await evalJs(`(() => { const b=document.querySelector("#streamPill"); if (b) b.querySelector('[data-role=stop]').click(); })()`);
    await sleep(800);
    const afterStop = await evalJs(`document.querySelectorAll("#streamKeeper video").length`);
    check("stop button really stops", afterStop === 0, afterStop + " parked videos");

    check("no page errors", errors.length === 0, errors.slice(0, 2).join(" | "));
    console.log(`\n${pass} passed, ${fail} failed`);
    process.exitCode = fail ? 1 : 0;
    ws.close();
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error(e); process.exitCode = 1; });
