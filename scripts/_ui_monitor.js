// Checks the full-screen monitor on the live wall: entering it fills the screen
// with a 2x2 wall, switching to carousel keeps only two streams alive and
// rotates the visible tile, and leaving full screen returns to the normal page.
//   KANJIA_PASS=... node scripts/_ui_monitor.js
const { spawn } = require("node:child_process");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9390);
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-monitor-" + Date.now()),
    "--no-first-run", "--window-size=1440,1000",
    "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore" });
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
    const evalJs = async (expr, userGesture = false) => {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true, userGesture });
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

    await evalJs(`location.hash = "#/live"`);
    for (let i = 0; i < 20; i++) {
      await sleep(600);
      if (await evalJs(`document.querySelectorAll("#lvGrid .tile").length > 0`)) break;
    }
    check("tiles rendered", (await evalJs(`document.querySelectorAll("#lvGrid .tile").length`)) > 0);

    await evalJs(`document.querySelector("#lvMonitor").click()`, true);
    await sleep(1500);
    const mon = await evalJs(`(() => {
      const pane = document.querySelector(".view-pane.monitor");
      const grid = document.querySelector("#lvGrid");
      const cols = grid ? getComputedStyle(grid).gridTemplateColumns.split(" ").filter(Boolean).length : 0;
      let cover = false;
      if (pane) {
        const r = pane.getBoundingClientRect();
        cover = r.width >= innerWidth - 2 && r.height >= innerHeight - 2;
      }
      return { fs: !!document.fullscreenElement, pane: !!pane, cols, cover,
               bar: !!document.querySelector("#lvMonBar") && getComputedStyle(document.querySelector("#lvMonBar")).display };
    })()`);
    // Headless Chrome refuses requestFullscreen, so the feature has a fallback
    // that covers the viewport; either one satisfies "monitor fills the screen".
    check("monitor fills the screen", mon && (mon.fs === true || mon.cover === true),
      mon && ("fullscreen=" + mon.fs + " cover=" + mon.cover));
    check("monitor mode is on", mon && mon.pane === true);
    check("wall is 2x2", mon && mon.cols === 2, mon && mon.cols + " columns");
    check("monitor bar is shown", mon && mon.bar === "flex", mon && mon.bar);

    // Carousel: one tile visible, only the current and the next one keep a stream.
    await evalJs(`document.querySelector('#lvMonMode button[data-m="carousel"]').click()`, true);
    await sleep(1200);
    const car = await evalJs(`(() => {
      const grid = document.querySelector("#lvGrid");
      const on = document.querySelector("#lvGrid .tile.on");
      return { cls: grid.className, active: on ? Number(on.dataset.i) : -1,
               streams: document.querySelectorAll("#lvGrid video").length,
               dots: document.querySelectorAll("#lvDots .dot-btn").length };
    })()`);
    check("carousel layout applied", !!(car && /carousel/.test(car.cls)), car && car.cls);
    check("one tile is active", !!(car && car.active >= 0), car && "active " + car.active);
    check("dots are rendered", !!(car && car.dots >= 2), car && car.dots + " dots");
    check("only two streams stay alive", !!(car && car.streams <= 2), car && car.streams + " videos");

    const first = car ? car.active : -1;
    await sleep(14000);
    const rotated = await evalJs(`(() => {
      const on = document.querySelector("#lvGrid .tile.on");
      return { active: on ? Number(on.dataset.i) : -1, streams: document.querySelectorAll("#lvGrid video").length };
    })()`);
    check("carousel moved on by itself", !!(rotated && rotated.active !== first), `${first} -> ${rotated && rotated.active}`);
    check("stream count stays small", !!(rotated && rotated.streams <= 2), rotated && rotated.streams + " videos");

    // Leaving full screen must also leave monitor mode.
    await send("Input.dispatchKeyEvent", { type: "keyDown", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
    await send("Input.dispatchKeyEvent", { type: "keyUp", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
    await sleep(1500);
    const after = await evalJs(`(() => ({
      fs: !!document.fullscreenElement,
      pane: !!document.querySelector(".view-pane.monitor"),
      cls: document.querySelector("#lvGrid").className,
    }))()`);
    check("left full screen", after && after.fs === false);
    check("monitor mode is off", after && after.pane === false);
    check("wall is back to normal", after && !/carousel/.test(after.cls), after && after.cls);

    check("no page errors", errors.length === 0, errors.slice(0, 2).join(" | "));
    console.log(`\n${pass} passed, ${fail} failed`);
    process.exitCode = fail ? 1 : 0;
    ws.close();
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error(e); process.exitCode = 1; });
