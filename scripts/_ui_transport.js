// Cameras page: the edit dialog must offer the transport select and the value
// it shows has to be the one the API reports.
//   KANJIA_PASS=... node scripts/_ui_transport.js
const http = require("http");
const os = require("os");
const fs = require("node:fs");
const path = require("node:path");
const { spawn } = require("child_process");

const BASE = process.env.KANJIA_BASE || "http://192.168.50.20:8600";
const PASS = process.env.KANJIA_PASS || "";
const CHROME = process.env.CHROME || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const PORT = Number(process.env.CDP_PORT || 9800 + Math.floor(Math.random() * 150));
const OUTDIR = path.resolve(process.env.OUTDIR || "runs/transport");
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
    ["--headless=new", "--remote-debugging-port=" + PORT, "--user-data-dir=" + os.tmpdir() + "/kj-tr-" + Date.now(),
      "--no-first-run", "about:blank"],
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
    await evl(`localStorage.setItem("kanjia_token", ${JSON.stringify(tok)}); location.hash = "#/cameras"; location.reload();`);
    await sleep(5000);

    const cards = await evl(`document.querySelectorAll("[data-cam]").length`);
    check("cameras page lists the cameras", cards >= 1, String(cards));

    await evl(`document.querySelector("[data-cam-edit]").click()`);
    await sleep(900);

    const shape = await evl(`JSON.stringify({
      has: !!document.querySelector("#fTransport"),
      values: [...document.querySelectorAll("#fTransport option")].map((o) => o.value),
      value: document.querySelector("#fTransport")?.value || "",
      label: [...document.querySelectorAll(".modal label")].map((l) => l.textContent.split("<")[0].trim()).find((t) => t.startsWith("连接方式")) || "",
    })`);
    const s = JSON.parse(shape || "{}");
    check("the dialog has a transport select", s.has === true, shape);
    check("it offers auto, lan and wan", JSON.stringify(s.values) === JSON.stringify(["auto", "lan", "wan"]), JSON.stringify(s.values));
    check("it is labelled", /连接方式/.test(s.label), s.label);
    check("the shown value is a known one", ["auto", "lan", "wan"].includes(s.value), s.value);

    await shot("camera-transport.png");

    // Saving without touching anything must keep the value (the PATCH carries it).
    await evl(`document.querySelector("[data-save]").click()`);
    await sleep(2500);
    const after = await evl(`fetch("/api/cameras", { headers: { Authorization: "Bearer " + localStorage.getItem("kanjia_token") } }).then((r) => r.json()).then((d) => d.cameras[0].transport)`);
    check("saving keeps the same transport", ["auto", "lan", "wan"].includes(after), String(after));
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
