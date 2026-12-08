// Live page: the PTZ panel must offer a D-pad when the lens has a motor
// session, and both the buttons and the arrow keys must reach the camera.
//   KANJIA_PASS=... node scripts/_ui_ptz.js
const http = require("http");
const os = require("os");
const fs = require("node:fs");
const path = require("node:path");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = Number(process.env.CDP_PORT || 9800 + Math.floor(Math.random() * 150));
const OUTDIR = path.resolve(process.env.OUTDIR || "runs/ptz");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail ? " - " + detail : ""}`);
}

function login() {
  return new Promise((res, rej) => {
    const u = new URL("/api/auth/login", BASE);
    const req = http.request(
      { hostname: u.hostname, port: u.port, path: u.pathname, method: "POST", headers: { "Content-Type": "application/json" } },
      (r) => {
        let d = "";
        r.on("data", (c) => (d += c));
        r.on("end", () => res(JSON.parse(d).token));
      }
    );
    req.on("error", rej);
    req.end(JSON.stringify({ username: "admin", password: PASS }));
  });
}

(async () => {
  fs.mkdirSync(OUTDIR, { recursive: true });
  const tok = await login();
  const child = spawn(
    CHROME,
    ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-ptz-" + Date.now(),
      "--no-first-run", "--autoplay-policy=no-user-gesture-required", "about:blank"],
    { stdio: "ignore" }
  );
  const waitJson = (p) =>
    new Promise((res) => {
      const t = setInterval(() => {
        http.get({ host: "127.0.0.1", port: PORT, path: p }, (r) => {
          let d = "";
          r.on("data", (c) => (d += c));
          r.on("end", () => {
            clearInterval(t);
            res(JSON.parse(d));
          });
        }).on("error", () => {});
      }, 200);
    });
  const targets = await waitJson("/json/list");
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  let id = 0;
  const pend = new Map();
  const errors = [];
  const send = (m, p) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method: m, params: p })); });
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (msg) => {
    const d = JSON.parse(msg.data);
    if (d.id && pend.has(d.id)) { pend.get(d.id)(d.result); pend.delete(d.id); }
    else if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
  };
  const evl = async (expr) => {
    const r = await send("Runtime.evaluate", { expression: expr, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + " " + (r.exceptionDetails.exception?.description || ""));
    return r.result ? r.result.value : undefined;
  };
  const shot = async (name) => {
    const r = await send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(path.join(OUTDIR, name), Buffer.from(r.data, "base64"));
  };

  try {
    await send("Runtime.enable");
    await send("Page.enable");
    await send("Page.navigate", { url: BASE + "/" });
    await sleep(1600);
    await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/live"; location.reload();`);
    await sleep(8000);

    // Open the panel of the first lens that reports a motor session.
    const opened = await evl(`(async () => {
      const btns = [...document.querySelectorAll('[data-act="ptz"]')].filter((b) => !b.classList.contains("hide"));
      for (const b of btns) {
        b.click();
        await new Promise((r) => setTimeout(r, 600));
        if (document.querySelector(".ptz-pad")) return "pad";
        document.querySelector(".modal .x, .modal [data-close]")?.click();
        await new Promise((r) => setTimeout(r, 300));
      }
      return btns.length ? "no-pad" : "no-button";
    })()`);
    check("a PTZ panel offers the D-pad", opened === "pad", String(opened));

    const shape = await evl(`JSON.stringify({
      pads: document.querySelectorAll(".ptz-pad").length,
      moves: [...document.querySelectorAll("[data-move]")].map((b) => b.dataset.move),
      presets: document.querySelectorAll("[data-preset]").length,
    })`);
    const s = JSON.parse(shape || "{}");
    check("the pad has four directions plus stop", (s.moves || []).length === 5 &&
      ["up", "left", "stop", "right", "down"].every((d) => s.moves.includes(d)), shape);

    // A click only prints the success line after the POST came back 200.
    await evl(`document.querySelector('[data-move="right"]').click()`);
    await sleep(1800);
    const afterClick = await evl(`document.querySelector("#ptzMsg")?.textContent || ""`);
    check("clicking right reaches the camera", /已向右转一步/.test(afterClick), afterClick);

    // Arrow keys go through the same path, which is the point of a step control.
    for (const type of ["keyDown", "keyUp"]) {
      await send("Input.dispatchKeyEvent", { type, key: "ArrowLeft", code: "ArrowLeft", windowsVirtualKeyCode: 37, nativeVirtualKeyCode: 37 });
    }
    await sleep(1800);
    const afterKey = await evl(`document.querySelector("#ptzMsg")?.textContent || ""`);
    check("the left arrow key reaches the camera", /已向左转一步/.test(afterKey), afterKey);

    await shot("ptz-pad.png");

    // The message must carry the failure reason rather than a silent no-op.
    const failed = await evl(`document.querySelector("#ptzMsg")?.className || ""`);
    check("no failure banner after the steps", !/err/.test(failed), failed);
    check("no page errors", errors.length === 0, errors.join(" | "));
  } catch (e) {
    check("script ran to the end", false, String(e && e.message));
  }

  const bad = results.filter((r) => !r.ok).length;
  console.log(`\n${results.length - bad}/${results.length} passed`);
  ws.close();
  child.kill();
  process.exit(bad ? 1 : 0);
})();
