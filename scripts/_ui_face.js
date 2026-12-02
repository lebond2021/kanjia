// Headless-Chrome acceptance for M13 face recognition UI: section renders,
// person create, face upload (real file), test photo, delete.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9338;
const IMG = process.env.FACE_IMG || path.join(__dirname, "..", "runs", "lena.jpg");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--incognito", `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-face-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  const fails = [];
  const ok = (name, cond, detail) => {
    console.log((cond ? "ok   " : "FAIL ") + name + (detail === undefined ? "" : "  " + JSON.stringify(detail)));
    if (!cond) fails.push(name);
  };

  let ws;
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });

    let id = 0;
    const pending = new Map();
    const problems = [];
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        msg.error ? rej(new Error(JSON.stringify(msg.error))) : res(msg.result);
        return;
      }
      if (msg.method === "Runtime.exceptionThrown") {
        const d = msg.params.exceptionDetails;
        problems.push("exception: " + ((d.exception && (d.exception.description || d.exception.value)) || d.text));
      }
      if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
        problems.push("console: " + msg.params.args.map((a) => a.value || a.description || a.type).join(" "));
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
      return out.result.value;
    };
    const until = async (expr, tries = 60, gap = 250) => {
      for (let i = 0; i < tries; i++) {
        const v = await evalJS(expr).catch(() => null);
        if (v) return v;
        await sleep(gap);
      }
      return null;
    };
    const setFile = async (selector, file) => {
      const r = await send("Runtime.evaluate", { expression: `document.querySelector(${JSON.stringify(selector)})`, objectGroup: "f" });
      if (!r.result || !r.result.objectId) throw new Error("no input for " + selector);
      await send("DOM.setFileInputFiles", { files: [file], objectId: r.result.objectId });
      return true;
    };

    await send("Page.enable");
    await send("Runtime.enable");
    await send("DOM.enable");
    await sleep(700);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return d.error || "no-token";
    })()`);
    ok("login", boot === "token-ok", boot);

    await evalJS(`location.hash = "#/settings"; location.reload(); "go"`);
    await sleep(1600);
    const navReady = await until(`document.querySelector('#setNav a[data-sec="face"]') ? 1 : 0`);
    ok("face nav present", !!navReady);
    await evalJS(`document.querySelector('#setNav a[data-sec="face"]').click(); "clicked"`);

    const ctrls = await until(`(() => {
      const ids = ["fOn","fKeep","fScore","fThr","fMargin","fPx","fCool","fPeople","pName","pAdd","ftFile","ftGo"];
      const have = ids.filter((i) => document.getElementById(i));
      return have.length === ids.length ? have.length : null;
    })()`);
    ok("face section controls", ctrls === 12, ctrls);

    const status = await evalJS(`(() => {
      const t = document.querySelector("#view").textContent || "";
      return { ready: /运行中|未运行/.test(t), people: /人物库/.test(t) };
    })()`);
    ok("status + library cards", status.ready && status.people, status);

    const name = "UI人脸-" + Math.random().toString(36).slice(2, 6);
    await evalJS(`(() => {
      const n = document.getElementById("pName"); n.value = ${JSON.stringify(name)};
      n.dispatchEvent(new Event("input", { bubbles: true }));
      document.getElementById("pAdd").click();
      return "sent";
    })()`);
    const created = await until(`(() => {
      const t = document.querySelector("#view").textContent || "";
      return t.includes(${JSON.stringify(name)}) ? 1 : 0;
    })()`, 80);
    ok("person created from UI", !!created);

    const rowID = await evalJS(`(() => {
      const rows = [...document.querySelectorAll("[data-face-add]")];
      const row = rows.find((b) => (b.closest("tr") || {}).textContent?.includes(${JSON.stringify(name)}));
      return row ? row.dataset.faceAdd : "";
    })()`);
    ok("person row has add button", !!rowID, rowID);

    await evalJS(`document.querySelector('[data-face-add="' + ${JSON.stringify(rowID)} + '"]').click(); "open"`);
    const picker = await until(`document.getElementById("fpScan") ? 1 : 0`);
    ok("picker modal opens", !!picker);

    // The picker is the primary path: no file dialog, pick a face the system
    // already detected. "扫描最近事件" backfills from past events.
    await evalJS(`document.getElementById("fpScan").click(); "scan"`);
    const tiles = await until(`document.querySelectorAll("#fpGrid .face-item").length || null`, 150);
    if (tiles) {
      ok("picker filled from detected faces", true, tiles);
      await evalJS(`document.querySelector("#fpGrid .face-item").click(); "pick"`);
      const picked = await evalJS(`(() => {
        const b = document.getElementById("fpGo");
        return b && !b.disabled ? 1 : 0;
      })()`);
      ok("picking a face enables enroll", picked === 1, picked);
      await evalJS(`document.getElementById("fpGo").click(); "go"`);
    } else {
      // No usable face in this scene is a valid outcome: the picker must say so
      // and keep the upload fallback, rather than offer a blurry crop.
      const empty = await until(`(() => {
        const g = document.getElementById("fpGrid");
        return g && /还没有可挑选的人脸/.test(g.textContent) ? 1 : 0;
      })()`, 30);
      ok("empty picker explains itself", !!empty);
      await setFile("#fpFile", IMG);
      await evalJS(`document.getElementById("fpUp").click(); "up"`);
    }
    const enrolled = await until(`(async () => {
      const r = await fetch("/api/persons", { headers: { Authorization: "Bearer " + localStorage.getItem("kanjia_token") } });
      const d = await r.json();
      const p = (d.persons || []).find((x) => x.name === ${JSON.stringify(name)});
      return p && p.face_count > 0 ? p.face_count : 0;
    })()`, 80);
    ok("face enrolled from picked candidate", !!enrolled, enrolled);

    await sleep(600);
    await setFile("#ftFile", IMG);
    await evalJS(`document.getElementById("ftGo").click(); "go"`);
    const tested = await until(`(() => {
      const out = document.getElementById("ftOut") || {};
      const t = out.textContent || "";
      if (/识别中/.test(t)) return null;
      return /检测分|没有检测到人脸/.test(t) ? t.replace(/\\s+/g, " ").trim().slice(0, 120) : null;
    })()`, 80);
    ok("test photo renders result", !!tested, tested);
    // Enrolled from a camera crop, so a studio photo may legitimately land as a
    // stranger: what matters is that every face gets a label.
    const labeled = !!(tested && (tested.includes(name) || tested.includes("陌生人")));
    ok("test photo labels the face", labeled, tested);

    // cleanup through the UI: delete button + confirm
    await evalJS(`(() => {
      const rows = [...document.querySelectorAll("[data-person-del]")];
      const row = rows.find((b) => (b.closest("tr") || {}).textContent?.includes(${JSON.stringify(name)}));
      if (row) row.click();
      return row ? "clicked" : "missing";
    })()`);
    const confirmed = await until(`document.querySelector("[data-yes]") ? 1 : 0`, 30);
    ok("delete asks for confirmation", !!confirmed);
    if (confirmed) {
      await evalJS(`document.querySelector("[data-yes]").click(); "yes"`);
    }
    const gone = await until(`(() => {
      const t = document.querySelector("#view").textContent || "";
      return t.includes(${JSON.stringify(name)}) ? 0 : 1;
    })()`, 60);
    ok("person deleted", !!gone);

    ok("no page errors", problems.length === 0, problems.slice(0, 4));
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }

  console.log(fails.length ? `\n${fails.length} failure(s): ${fails.join(", ")}` : "\nall face UI checks passed");
  process.exit(fails.length ? 1 : 0);
}

main().catch((e) => { console.error(e); process.exit(1); });
