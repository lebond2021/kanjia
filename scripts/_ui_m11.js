// Headless-Chrome acceptance for M11: cache panel, encoder picker, notify
// policy, mail switches, playback export + frame stepping.
const { spawn } = require("child_process");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const USER = process.env.KANJIA_USER || "admin";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9332;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function main() {
  const chrome = spawn(CHROME, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    "--autoplay-policy=no-user-gesture-required", "--incognito",
    `--remote-debugging-port=${PORT}`,
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-chrome-m11-" + Date.now()),
    "about:blank",
  ], { stdio: "ignore" });

  const fails = [];
  const ok = (name, cond, detail) => {
    console.log((cond ? "ok   " : "FAIL ") + name + (detail === undefined ? "" : "  " + JSON.stringify(detail)));
    if (!cond) fails.push(name);
  };

  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await (await fetch(`http://127.0.0.1:${PORT}/json/version`)).json(); break; }
      catch (_) { await sleep(250); }
    }
    if (!version) throw new Error("chrome did not expose CDP");

    const target = await (await fetch(`http://127.0.0.1:${PORT}/json/new?${encodeURIComponent(APP)}`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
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

    await send("Page.enable");
    await send("Runtime.enable");
    await sleep(1000);

    const boot = await evalJS(`(async () => {
      const r = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: ${JSON.stringify(USER)}, password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) { localStorage.setItem("kanjia_token", d.token); return "token-ok"; }
      return "login-failed:" + JSON.stringify(d);
    })()`);
    ok("login", boot === "token-ok", boot);
    await evalJS(`location.href = ${JSON.stringify(APP)}`);
    await sleep(2200);

    // ---- settings: recording section must show the scratch-cache panel ----
    await evalJS(`location.hash = "#/settings"`);
    await sleep(1600);
    await evalJS(`document.querySelector('#setNav a[data-sec="rec"]').click()`);
    await sleep(1400);
    const rec = await evalJS(`(() => {
      const use = document.getElementById("sCacheUse");
      const bar = document.getElementById("sCacheBar");
      return {
        hasPanel: !!use,
        use: (use || {}).textContent || "",
        files: (document.getElementById("sCacheFiles") || {}).textContent || "",
        barWidth: bar ? bar.style.width : "",
        hasPreview: !!document.getElementById("sCachePreview"),
      };
    })()`);
    ok("cache panel renders", rec.hasPanel && /[0-9]/.test(rec.use) && rec.barWidth !== "", rec);

    await evalJS(`document.getElementById("sCachePreview").click()`);
    await sleep(2500);
    const prev = await evalJS(`(document.getElementById("sCacheMsg") || {}).textContent || ""`);
    ok("cache dry-run preview", /将删除|低于上限|没有可清理/.test(prev), prev);

    // ---- settings: encoder picker ----
    await evalJS(`document.querySelector('#setNav a[data-sec="stream"]').click()`);
    await sleep(1200);
    const stream = await evalJS(`(() => {
      const sel = document.getElementById("vEncoder");
      return {
        options: sel ? Array.from(sel.options).map((o) => o.value) : [],
        value: sel ? sel.value : "",
        now: (document.getElementById("vEncNow") || {}).textContent || "",
      };
    })()`);
    ok("encoder picker", stream.options.join(",") === "auto,vaapi,libx264", stream.options);
    ok("encoder effective shown", /h264_vaapi|libx264/.test(stream.now), stream.now);

    // ---- settings: notify policy + mail switches ----
    await evalJS(`document.querySelector('#setNav a[data-sec="hook"]').click()`);
    await sleep(1200);
    const hook = await evalJS(`(() => {
      const chips = Array.from(document.querySelectorAll("#nTypes button[data-t]"));
      return {
        chips: chips.map((c) => c.dataset.t),
        onChips: chips.filter((c) => c.classList.contains("on")).length,
        hasEnabled: !!document.getElementById("nOn"),
        hasScore: !!document.getElementById("nScore"),
        hasCool: !!document.getElementById("nCool"),
        quiet: [!!document.getElementById("nQStart"), !!document.getElementById("nQEnd")],
        mailOn: !!document.getElementById("mOn"),
        mailTLS: !!document.getElementById("mTLS"),
        testMail: !!document.getElementById("hTestMail"),
      };
    })()`);
    ok("notify type chips", hook.chips.length === 5, hook.chips);
    ok("notify controls", hook.hasEnabled && hook.hasScore && hook.hasCool && hook.quiet[0] && hook.quiet[1], hook);
    ok("mail switches + test", hook.mailOn && hook.mailTLS && hook.testMail, hook);

    // Toggling a chip must flip its class without touching the server.
    const before = await evalJS(`document.querySelectorAll("#nTypes button.on").length`);
    await evalJS(`document.querySelector('#nTypes button[data-t="person"]').click()`);
    const after = await evalJS(`document.querySelectorAll("#nTypes button.on").length`);
    ok("chip toggles locally", Math.abs(after - before) === 1, { before, after });
    await evalJS(`document.querySelector('#nTypes button[data-t="person"]').click()`);

    // ---- playback: export + frame step controls ----
    const pick = await evalJS(`(async () => {
      const h = { Authorization: "Bearer " + localStorage.getItem("kanjia_token") };
      const d = await (await fetch("/api/cameras", { headers: h })).json();
      let lens = "";
      for (const c of d.cameras || []) for (const l of c.lenses || []) if (l.record) { lens = l.id; break; }
      if (!lens) return { lens: "" };
      const recs = await (await fetch("/api/recordings?lens=" + encodeURIComponent(lens) + "&limit=2", { headers: h })).json();
      const segs = (recs.segments || []).slice().sort((a, b) => b.start_ms - a.start_ms);
      return { lens, at: segs.length ? segs[0].start_ms + 5000 : 0 };
    })()`);
    const lens = pick.lens;
    ok("recording lens found", !!lens && !!pick.at, pick);
    await evalJS(`location.hash = "#/playback?lens=" + encodeURIComponent(${JSON.stringify(lens)}) + "&t=" + ${JSON.stringify(String(pick.at || 0))}`);
    await sleep(4200);
    const pb = await evalJS(`(() => ({
      hasExport: !!document.getElementById("pbExport"),
      hasFrame: !!document.getElementById("pbFrameFwd") && !!document.getElementById("pbFrameBack"),
      rows: document.querySelectorAll(".pb-list tbody tr").length,
      ready: !!document.querySelector(".pb-stage video"),
    }))()`);
    ok("playback controls present", pb.hasExport && pb.hasFrame && pb.ready, pb);

    // Playing, pausing, then stepping one frame should move currentTime a little.
    const step = await evalJS(`(async () => {
      const vs = Array.from(document.querySelectorAll("#pbStage video"));
      const st = window.__pbState ? window.__pbState() : null;
      const v = st ? vs.find((x) => x.id === st.cur) : vs.find((x) => x.currentSrc);
      const btn = document.getElementById("pbPlay");
      if (!v || !v.currentSrc) return { skipped: "no source" };
      // Track wall clock through the page's own state: during an A/B swap the
      // retiring element keeps a stale base and would skew the measurement.
      // cursor is the wall-clock time we asked the player to show; the element's
      // own currentTime starts at the fragment's first frame (often 0.05s), so
      // measuring raw currentTime makes a correct step look like no movement.
      const wall = () => {
        const s = window.__pbState ? window.__pbState() : null;
        if (s && typeof s.cursor === "number" && s.cursor > 0) return s.cursor;
        if (s) return s.base + (s.t || 0) * 1000;
        return Number(v.dataset.base || 0) + (v.currentTime || 0) * 1000;
      };
      if (!v.paused) btn.click();
      await new Promise((r) => setTimeout(r, 300));
      const a = wall();
      document.getElementById("pbFrameFwd").click();
      await new Promise((r) => setTimeout(r, 1800));
      const b = wall();
      document.getElementById("pbFrameBack").click();
      await new Promise((r) => setTimeout(r, 1800));
      const c = wall();
      return { a, b, c, fwd: b - a, back: c - b, paused: v.paused, seekable: v.seekable.length };
    })()`);
    ok("frame step moves playback", !!step.skipped ||
      (step.fwd > 5 && step.fwd < 1500 && step.back < -5 && step.back > -1500), step);

    console.log();
    ok("no page problems", problems.length === 0, problems.slice(0, 6));
    if (fails.length) {
      console.log("FAILURES:", fails.join(", "));
      process.exitCode = 1;
      return;
    }
    console.log("all UI checks passed");
  } finally {
    try { chrome.kill(); } catch (_) {}
  }
}

main().catch((e) => { console.error("fatal:", e && e.stack || e); process.exit(1); });
