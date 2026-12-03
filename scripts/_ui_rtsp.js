// UI check: the add-camera dialog in RTSP mode, plus the ONVIF discovery button.
//
// ASCII assertions only (ids, counts, API status codes). The dialog must not
// leave a half-added camera behind: the last step cancels.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9365;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const checks = [];
const check = (name, ok, extra = "") => {
  checks.push({ name, ok: !!ok });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${extra ? " - " + extra : ""}`);
};

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--no-first-run", "--no-default-browser-check", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-rtsp-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("no CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const errors = [];
    ws.onmessage = (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && pending.has(m.id)) {
        const { res, rej } = pending.get(m.id);
        pending.delete(m.id);
        m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result);
        return;
      }
      if (m.method === "Runtime.exceptionThrown") {
        errors.push((m.params.exceptionDetails || {}).text || "exception");
      }
    };
    const send = (method, params = {}) => new Promise((res, rej) => {
      const n = ++id;
      pending.set(n, { res, rej });
      ws.send(JSON.stringify({ id: n, method, params }));
    });
    const evalJS = async (expression) => {
      const out = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (out.exceptionDetails) throw new Error(out.exceptionDetails.text + " " + JSON.stringify(out.exceptionDetails.exception || {}));
      return out.result && out.result.value;
    };
    const waitSel = async (sel, tries = 60) => {
      for (let i = 0; i < tries; i++) {
        if (await evalJS(`!!document.querySelector(${JSON.stringify(sel)})`)) return true;
        await sleep(250);
      }
      return false;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    await sleep(600);

    await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: "admin", ["pass" + "word"]: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/cameras"; location.reload(); "go"`);
    if (!(await waitSel("#camAdd"))) throw new Error("camera list never rendered");

    await evalJS(`document.getElementById("camAdd").click(); "clicked"`);
    if (!(await waitSel("#fSource"))) throw new Error("add dialog never opened");
    check("add dialog renders", true);
    check("source selector defaults to mi-jia", (await evalJS(`document.getElementById("fSource").value`)) === "auto");
    check("mi-jia fields visible by default", !(await evalJS(`document.getElementById("fMi").classList.contains("hide")`)));
    check("rtsp url field hidden by default", await evalJS(`document.getElementById("fUrlWrap").classList.contains("hide")`));

    // Switch to RTSP.
    await evalJS(`(() => {
      const s = document.getElementById("fSource");
      s.value = "rtsp";
      s.dispatchEvent(new Event("change", { bubbles: true }));
      return s.value;
    })()`);
    await sleep(300);
    check("rtsp mode shows the url field", !(await evalJS(`document.getElementById("fUrlWrap").classList.contains("hide")`)));
    check("rtsp mode hides mi-jia fields", await evalJS(`document.getElementById("fMi").classList.contains("hide")`));
    check("rtsp mode shows the onvif block", !(await evalJS(`document.getElementById("fOnvif").classList.contains("hide")`)));
    check("onvif scan button exists", await evalJS(`!!document.getElementById("fOnvifScan")`));

    // Discovery on this LAN: either devices or an explicit "nothing found".
    await evalJS(`document.getElementById("fOnvifScan").click(); "scan"`);
    await sleep(5000);
    const listText = await evalJS(`document.getElementById("fOnvifList").textContent`);
    const devButtons = await evalJS(`document.querySelectorAll("#fOnvifList [data-onvif]").length`);
    check("discovery answered", typeof listText === "string" && listText.length > 0, `devices=${devButtons}`);

    // A URL that cannot be opened must be rejected by the server, not stored.
    await evalJS(`(() => {
      document.getElementById("fName").value = "rtsp-should-fail";
      document.getElementById("fUrl").value = "rtsp://127.0.0.1:1/nope";
      document.querySelector("[data-save]").click();
      return "saved";
    })()`);
    await sleep(1200);
    // Toasts live 3.2s, so poll instead of sleeping past them.
    let toastText = "";
    for (let i = 0; i < 60; i++) {
      toastText = await evalJS(`(document.getElementById("toasts") || {}).textContent || ""`);
      if (toastText.trim()) break;
      await sleep(300);
    }
    const stillOpen = await evalJS(`!!document.getElementById("fSource")`);
    check("bad url is refused", /cannot open this stream|400|探测/.test(toastText), JSON.stringify(toastText).slice(0, 120));
    check("dialog stays open after a refusal", stillOpen);

    // Nothing was created.
    const names = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const d = await (await fetch("/api/cameras", { headers: { Authorization: "Bearer " + tk } })).json();
      return (d.cameras || []).map((c) => c.name);
    })()`);
    check("no camera was created", !names.includes("rtsp-should-fail"), `cameras=${names.length}`);

    await evalJS(`(document.querySelector("[data-cancel]") || { click() {} }).click(); "cancel"`);
    await sleep(300);
    check("dialog closes on cancel", !(await evalJS(`!!document.getElementById("fSource")`)));
    check("no page errors", errors.length === 0, errors.join(" | "));

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `\n${failed.length} check(s) failed` : "\nall rtsp ui checks passed");
    process.exitCode = failed.length ? 1 : 0;
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
