// Checks the share viewer: it must not reload when the tab comes back, and it
// must offer grid / 2x2 / carousel with only two live streams in carousel mode.
//   node scripts/_share_modes.js   (reads runs/share_token.txt)
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const PORT = Number(process.env.CDP_PORT || 9391);
const CDP = `http://127.0.0.1:${PORT}`;
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const URL_ = process.env.SHARE_URL || fs.readFileSync("runs/share_token.txt", "utf8").trim();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let pass = 0;
let fail = 0;
function check(name, ok, detail) {
  if (ok) { pass++; console.log("PASS " + name + (detail ? " - " + detail : "")); }
  else { fail++; console.log("FAIL " + name + (detail ? " - " + detail : "")); }
}

async function main() {
  const child = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-share-" + Date.now()),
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
      if (m.method === "Network.requestWillBeSent" && /\/api\/share\/.+\/live\//.test(m.params.request.url)) liveRequests++;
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

    await send("Page.navigate", { url: URL_ });
    let ready = false;
    for (let i = 0; i < 25; i++) {
      await sleep(700);
      ready = await evalJs(`!!(window.__share && window.__share.tiles)`);
      if (ready) break;
    }
    check("share page booted", ready === true);
    const info = await evalJs(`(() => ({ boots: window.__share.boots, tiles: window.__share.tiles,
      players: window.__share.players.size, mode: window.__share.mode }))()`);
    check("three tiles", info && info.tiles === 3, info && String(info.tiles));
    // The board default is carousel, so exactly two streams (current + next)
    // should be running at boot; wall mode is checked further down.
    check("streams match the default mode", info && info.players === 2, info && String(info.players));
    check("default mode comes from the board", info && info.mode === "carousel", info && info.mode);

    // Carousel keeps only the visible lens and the next one.
    await sleep(1500);
    const car = await evalJs(`(() => {
      const on = document.querySelector(".share-tile.on");
      return { cls: document.querySelector("#shGrid").className,
               active: on ? Number(on.dataset.i) : -1,
               players: window.__share.players.size,
               dots: document.querySelectorAll("#shDots .dot-btn").length };
    })()`);
    check("carousel class applied", !!(car && /carousel/.test(car.cls)), car && car.cls);
    check("one tile visible", !!(car && car.active >= 0), car && "active " + car.active);
    check("only two players kept", !!(car && car.players <= 2), car && car.players + " players");
    check("dots rendered", !!(car && car.dots === 3), car && car.dots + " dots");

    const first = car ? car.active : -1;
    await sleep(14000);
    const rotated = await evalJs(`(() => { const on=document.querySelector(".share-tile.on");
      return { active: on ? Number(on.dataset.i) : -1, players: window.__share.players.size }; })()`);
    check("carousel rotated", !!(rotated && rotated.active !== first), `${first} -> ${rotated && rotated.active}`);

    // Wall mode is a fixed 2x2 and brings every stream back.
    await evalJs(`window.__share.setMode("wall")`);
    await sleep(2500);
    const wall = await evalJs(`(() => {
      const g = document.querySelector("#shGrid");
      return { cls: g.className, cols: getComputedStyle(g).gridTemplateColumns.split(" ").filter(Boolean).length,
               players: window.__share.players.size };
    })()`);
    check("wall class applied", !!(wall && /wall/.test(wall.cls)), wall && wall.cls);
    check("wall is two columns", !!(wall && wall.cols === 2), wall && wall.cols + " columns");
    check("all streams back in wall mode", !!(wall && wall.players === 3), wall && wall.players + " players");

    // Coming back to the tab must not reload the page.
    const before = await evalJs(`({ boots: window.__share.boots, players: window.__share.players.size })`);
    const reqBefore = liveRequests;
    await evalJs(`(() => {
      Object.defineProperty(document, "hidden", { value: false, configurable: true });
      Object.defineProperty(document, "visibilityState", { value: "visible", configurable: true });
      document.dispatchEvent(new Event("visibilitychange"));
      return true;
    })()`);
    await sleep(1500);
    const after = await evalJs(`({ boots: window.__share.boots, players: window.__share.players.size,
      alive: [...window.__share.players.values()].filter((p) => !p.stopped).length })`);
    check("page did not reload", after && after.boots === before.boots, `${before.boots} -> ${after.boots}`);
    check("no reconnects on return", liveRequests === reqBefore, `${reqBefore} -> ${liveRequests}`);
    check("streams still running", after && after.alive === 3, after && after.alive + " alive");

    check("no page errors", errors.length === 0, errors.slice(0, 2).join(" | "));
    console.log(`\n${pass} passed, ${fail} failed`);
    process.exitCode = fail ? 1 : 0;
    ws.close();
  } finally {
    child.kill();
  }
}

main().catch((e) => { console.error(e); process.exitCode = 1; });
