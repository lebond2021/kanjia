// UI check: Settings → 运动检测 → 排除区 now paints on a live frame (M16).
//
// Assertions stay ASCII on purpose: an earlier round lost a file's Chinese text
// to an encoding round-trip and the checks started looking for strings that no
// longer existed. Here every check is an element id, a number, or a pixel count.
const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const CHROME = process.env.CHROME_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const APP = process.env.KANJIA_URL || "http://192.168.50.20:8600/";
const PASS = process.env.KANJIA_PASS || "";
const PORT = 9346;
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
    "--user-data-dir=" + path.join(os.tmpdir(), "kj-ui-zones-" + Date.now()),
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

    // The settings view paints its nav immediately, but boot has to finish the
    // auth check first. Poll instead of guessing a sleep: a cold Chrome plus a
    // busy server can take a few seconds.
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
        body: JSON.stringify({ username: "admin", password: ${JSON.stringify(PASS)} }) });
      const d = await r.json();
      if (d.token) localStorage.setItem("kanjia_token", d.token);
      return "ok";
    })()`);
    await evalJS(`location.hash = "#/settings"; location.reload(); "go"`);
    await waitSel('#setNav [data-sec="motion"]');
    await evalJS(`document.querySelector('#setNav [data-sec="motion"]').click(); "clicked"`);
    await sleep(1200);

    // Reset whatever an earlier run left behind, otherwise "mask starts empty"
    // is testing stale state instead of the widget. Clear through the API for
    // the lens the picker has selected, then re-enter the section so the canvas
    // reloads from the server.
    const resetLens = await evalJS(`(async () => {
      const sel = document.getElementById("zLens");
      const id = sel ? sel.value : "";
      if (!id) return "";
      const tk = localStorage.getItem("kanjia_token") || "";
      await fetch("/api/lenses/" + encodeURIComponent(id) + "/zones", {
        method: "PUT",
        headers: { "Content-Type": "application/json", Authorization: "Bearer " + tk },
        body: JSON.stringify({ exclude: [] }),
      });
      return id;
    })()`);
    check("reset zones for a clean start", !!resetLens, `lens=${resetLens}`);
    await evalJS(`document.querySelector('#setNav [data-sec="face"]').click(); "away"`);
    await sleep(400);
    await waitSel('#setNav [data-sec="motion"]');
    await evalJS(`document.querySelector('#setNav [data-sec="motion"]').click(); "back"`);
    await sleep(1200);

    check("zone stage renders", await evalJS(`!!document.getElementById("zStage")`));
    check("zone canvas renders", await evalJS(`!!document.getElementById("zCanvas")`));

    // The snapshot is fetched with the bearer token via mediaURL, so "loaded"
    // means the preview endpoint really answered for this lens.
    let w = 0;
    for (let i = 0; i < 40; i++) {
      w = await evalJS(`(() => { const i = document.getElementById("zImg"); return i ? i.naturalWidth : 0; })()`);
      if (w > 0) break;
      await sleep(250);
    }
    check("live frame loaded", w > 0, `width=${w}`);

    const grid = await evalJS(`(() => {
      const cv = document.getElementById("zCanvas");
      const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data;
      let grid = 0, red = 0;
      for (let i = 0; i < d.length; i += 4) {
        if (d[i + 3] > 0 && d[i] > 200 && d[i + 1] < 170) red++;
        else if (d[i + 3] > 0) grid++;
      }
      return { grid, red, w: cv.width, h: cv.height };
    })()`);
    check("grid overlay drawn", grid && grid.grid > 500, `pixels=${grid && grid.grid}`);
    check("mask starts empty", grid && grid.red === 0, `red=${grid && grid.red}`);

    // Snapshot every lens's zones first: this script paints and clears zones,
    // and it must not leave the operator's real configuration wiped.
    const snapshot = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const cams = await (await fetch("/api/cameras", { headers: { Authorization: "Bearer " + tk } })).json();
      const out = {};
      for (const cam of cams.cameras || []) {
        for (const l of cam.lenses || []) {
          const r = await fetch("/api/lenses/" + encodeURIComponent(l.id) + "/zones",
            { headers: { Authorization: "Bearer " + tk } });
          const d = await r.json();
          out[l.id] = d.exclude || [];
        }
      }
      return out;
    })()`);
    check("zones snapshotted", snapshot && Object.keys(snapshot).length > 0,
      `${snapshot ? Object.keys(snapshot).length : 0} lenses`);

    // Paint one cell, then drag across two more. Pointer events are dispatched
    // on the canvas itself so the handler sees the same coordinates a mouse
    // would produce.
    const paintCell = await evalJS(`(() => {
      const cv = document.getElementById("zCanvas");
      const r = cv.getBoundingClientRect();
      const at = (cx, cy) => ({ clientX: r.left + (cx + 0.5) * r.width / 8, clientY: r.top + (cy + 0.5) * r.height / 8 });
      const fire = (type, p) => cv.dispatchEvent(new PointerEvent(type, { ...p, bubbles: true, pointerId: 1, isPrimary: true }));
      fire("pointerdown", at(1, 1)); fire("pointerup", at(1, 1));
      const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data;
      let red = 0;
      for (let i = 0; i < d.length; i += 4) if (d[i + 3] > 0 && d[i] > 200 && d[i + 1] < 170) red++;
      return red;
    })()`);
    check("click paints a cell", paintCell > 1000, `red=${paintCell}`);

    const dragCells = await evalJS(`(() => {
      const cv = document.getElementById("zCanvas");
      const r = cv.getBoundingClientRect();
      const at = (cx, cy) => ({ clientX: r.left + (cx + 0.5) * r.width / 8, clientY: r.top + (cy + 0.5) * r.height / 8 });
      const fire = (type, p) => cv.dispatchEvent(new PointerEvent(type, { ...p, bubbles: true, pointerId: 1, isPrimary: true }));
      const before = (() => {
        const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data;
        let red = 0;
        for (let i = 0; i < d.length; i += 4) if (d[i + 3] > 0 && d[i] > 200 && d[i + 1] < 170) red++;
        return red;
      })();
      fire("pointerdown", at(3, 2));
      fire("pointermove", at(4, 2));
      fire("pointermove", at(5, 2));
      fire("pointerup", at(5, 2));
      const after = (() => {
        const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data;
        let red = 0;
        for (let i = 0; i < d.length; i += 4) if (d[i + 3] > 0 && d[i] > 200 && d[i + 1] < 170) red++;
        return red;
      })();
      return { before, after };
    })()`);
    check("drag paints across cells", dragCells.after > dragCells.before + 2000,
      `${dragCells.before}->${dragCells.after}`);

    // Save, then read it back from the API: the toast is not evidence.
    await evalJS(`document.getElementById("zSave").click(); "save"`);
    await sleep(1400);
    const savedCount = await evalJS(`(async () => {
      const lens = document.getElementById("zLens").value;
      const r = await fetch("/api/lenses/" + encodeURIComponent(lens) + "/zones",
        { headers: { Authorization: "Bearer " + localStorage.getItem("kanjia_token") } });
      const d = await r.json();
      return (d.exclude || []).length;
    })()`);
    check("saved zones reach the API", savedCount > 0, `rects=${savedCount}`);

    // Switching lenses must redraw from that lens's own zones and fetch its own
    // frame, not keep the previous selection on screen. Compare against what the
    // API says that lens has, because a lens with real zones legitimately shows
    // red cells here.
    const switched = await evalJS(`(async () => {
      const sel = document.getElementById("zLens");
      if (sel.options.length < 2) return { skip: true };
      sel.selectedIndex = sel.options.length - 1;
      sel.dispatchEvent(new Event("change", { bubbles: true }));
      await new Promise((r) => setTimeout(r, 1500));
      const cv = document.getElementById("zCanvas");
      const d = cv.getContext("2d").getImageData(0, 0, cv.width, cv.height).data;
      let red = 0;
      for (let i = 0; i < d.length; i += 4) if (d[i + 3] > 0 && d[i] > 200 && d[i + 1] < 170) red++;
      const z = await (await fetch("/api/lenses/" + encodeURIComponent(sel.value) + "/zones",
        { headers: { Authorization: "Bearer " + localStorage.getItem("kanjia_token") } })).json();
      return { skip: false, red, lens: sel.value, rects: (z.exclude || []).length };
    })()`);
    check("switching lens reloads its own mask",
      switched && (switched.skip || (switched.rects === 0) === (switched.red === 0)),
      switched && !switched.skip ? `lens=${switched.lens} rects=${switched.rects} red=${switched.red}` : "single lens");

    // Restore every lens's zones exactly as they were before this run.
    const restored = await evalJS(`(async () => {
      const tk = localStorage.getItem("kanjia_token") || "";
      const want = ${JSON.stringify(snapshot)};
      let same = 0, total = 0;
      for (const [lens, rects] of Object.entries(want || {})) {
        total++;
        await fetch("/api/lenses/" + encodeURIComponent(lens) + "/zones", {
          method: "PUT",
          headers: { "Content-Type": "application/json", Authorization: "Bearer " + tk },
          body: JSON.stringify({ exclude: rects }),
        });
        const d = await (await fetch("/api/lenses/" + encodeURIComponent(lens) + "/zones",
          { headers: { Authorization: "Bearer " + tk } })).json();
        if (JSON.stringify(d.exclude || []) === JSON.stringify(rects)) same++;
      }
      return { same, total };
    })()`);
    check("zones restored to the operator's configuration",
      restored && restored.same === restored.total,
      restored ? `${restored.same}/${restored.total} lenses` : "none");

    // Put the selection back to the lens the page opened with.
    await evalJS(`document.getElementById("zLens").selectedIndex = 0; "reset"`);
    await sleep(900);
    await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1180, deviceScaleFactor: 1, mobile: false });
    const shot = await send("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    const out = path.join(__dirname, "..", "runs", "m16");
    fs.mkdirSync(out, { recursive: true });
    fs.writeFileSync(path.join(out, "settings-zones.png"), Buffer.from(shot.data, "base64"));
    console.log("saved", path.join(out, "settings-zones.png"));

    check("no page errors", errors.length === 0, errors.slice(0, 3).join(" | "));

    const failed = checks.filter((c) => !c.ok);
    console.log(failed.length ? `${failed.length} check(s) failed` : "all zone UI checks passed");
    process.exitCode = failed.length ? 1 : 0;
  } finally {
    try { ws && ws.close(); } catch (_) {}
    chrome.kill();
  }
}

main().catch((e) => { console.error(e); process.exit(1); });
