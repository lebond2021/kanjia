// views/sync.js — several lenses on one wall clock.
//
// Single-lens playback already exists and is the right tool for "what happened
// at 14:32". This view answers a different question: "the gate and the yard both
// saw something at 14:32 — show me both, in step". One clock drives every pane;
// a pane that has no recording at that instant says so instead of freezing on an
// old frame and pretending.

import { api, mediaURL } from "../api.js";
import { lensList, lensName } from "../store.js";
import { esc, fmtHM, fmtDur, dayKey, startOfDay, colorOf } from "../util.js";
import { icon, toast, empty } from "../ui.js";

const MAX_PANES = 4;
const SPEEDS = [1, 2, 4, 8];
const DRIFT_MS = 2000;      // beyond this a pane is re-seeked instead of nudged
const DAY_MS = 86400e3;

export async function render(root, query = {}) {
  const lenses = lensList();
  if (!lenses.length) {
    root.innerHTML = empty("还没有镜头可以回放");
    return;
  }

  const normDay = (s) => {
    const m = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(String(s ?? "").trim());
    return m ? `${m[1]}-${String(m[2]).padStart(2, "0")}-${String(m[3]).padStart(2, "0")}` : "";
  };
  let day = normDay(query.day) || dayKey(Date.now());
  const picked = new Set(lenses.slice(0, Math.min(MAX_PANES, lenses.length)).map((l) => l.id));

  const data = new Map();     // lens id -> { segments, events }
  const panes = new Map();    // lens id -> { el, video, segId, baseMS, hasSeg }
  let clock = startOfDay(new Date(day + "T00:00:00").getTime());
  let playing = false;
  let speed = 1;
  let raf = 0;
  let last = 0;

  root.innerHTML = `
    <div class="page-head">
      <div><h2>多镜头</h2><p class="sub">同一个时刻一起看：一条时间轴驱动所有画面，没录像的镜头会直接说明。</p></div>
      <div class="page-actions">
        <div class="seg" id="syMode" role="group" aria-label="回放模式">
          <button data-mode="single" aria-pressed="false">单镜头</button>
          <button data-mode="multi" class="on" aria-pressed="true">多镜头</button>
        </div>
        <span class="badge" id="syClock">--:--:--</span>
        <button class="btn sm subtle" id="syToday">${icon("refresh")}今天</button>
      </div>
    </div>

    <div class="toolbar">
      <div class="chips" id="syLenses"></div>
      <label class="toolbar-field"><span>日期</span>
        <input type="date" id="syDate" value="${day}">
      </label>
      <button class="btn sm icon" id="syPrevDay" title="前一天" aria-label="前一天">${icon("prev")}</button>
      <button class="btn sm icon" id="syNextDay" title="后一天" aria-label="后一天">${icon("next")}</button>
      <span class="grow"></span>
      <button class="btn sm" id="syPlay">${icon("play")}播放</button>
      <button class="btn sm icon" id="syBack" title="后退 10 秒" aria-label="后退 10 秒">${icon("stepback")}</button>
      <button class="btn sm icon" id="syFwd" title="前进 10 秒" aria-label="前进 10 秒">${icon("stepfwd")}</button>
      <select id="sySpeed" title="播放速度">${SPEEDS.map((s) => `<option value="${s}" ${s === 1 ? "selected" : ""}>${s}×</option>`).join("")}</select>
      <button class="btn sm subtle" id="syNext" title="跳到下一个事件">下一个事件${icon("next")}</button>
    </div>

    <div class="sync-grid" id="syGrid"></div>

    <div class="card sync-tl">
      <div class="ev-den-head"><span>时间轴</span><span class="grow"></span><span class="dim" id="syInfo"></span></div>
      <canvas id="syCanvas" height="120"></canvas>
    </div>`;

  const $ = (id) => root.querySelector("#" + id);

  function renderChips() {
    $("syLenses").innerHTML = lenses.map((l) => `
      <button class="chip-btn ${picked.has(l.id) ? "on" : ""}" data-lens="${esc(l.id)}"
        title="${esc(l.name)}">${esc(l.name)}</button>`).join("");
  }

  function renderPanes() {
    const ids = lenses.filter((l) => picked.has(l.id)).slice(0, MAX_PANES);
    $("syGrid").innerHTML = ids.length
      ? ids.map((l) => `
        <figure class="sync-pane" data-lens="${esc(l.id)}">
          <video playsinline muted preload="metadata"></video>
          <div class="sync-off hide">此刻没有录像</div>
          <figcaption><b>${esc(l.name)}</b><span class="dim" data-state></span></figcaption>
        </figure>`).join("")
      : empty("选一路镜头开始");
    panes.clear();
    $("syGrid").querySelectorAll(".sync-pane").forEach((el) => {
      panes.set(el.dataset.lens, {
        el, video: el.querySelector("video"), segId: -1, baseMS: 0, hasSeg: false,
      });
    });
  }

  const dayStartMS = () => startOfDay(new Date(day + "T00:00:00").getTime());

  async function loadDay() {
    const from = dayStartMS();
    const to = from + DAY_MS;
    const ids = [...picked].slice(0, MAX_PANES);
    await Promise.all(ids.map(async (id) => {
      const [rec, ev] = await Promise.all([
        api(`/api/recordings?lens=${encodeURIComponent(id)}&from=${from}&to=${to}&limit=2000`).catch(() => ({ segments: [] })),
        api(`/api/events?lens=${encodeURIComponent(id)}&from=${from}&to=${to}&limit=500`).catch(() => ({ events: [] })),
      ]);
      data.set(id, {
        segments: (rec.segments || []).slice().sort((a, b) => a.start_ms - b.start_ms),
        events: ev.events || [],
      });
    }));
    // Start where there is actually something to watch: "now" when today is
    // still being recorded, otherwise the first segment of the day.
    let first = 0;
    for (const id of ids) {
      const s = (data.get(id) || {}).segments || [];
      if (s.length && (!first || s[0].start_ms < first)) first = s[0].start_ms;
    }
    const nowMS = Date.now();
    // dayKey() is unpadded ("2026-12-3"), the date input is padded, so compare
    // day starts rather than strings.
    const live = dayStartMS() === startOfDay(nowMS) && ids.some((id) => segAt(id, nowMS));
    let last = 0;
    for (const id of ids) {
      const s = (data.get(id) || {}).segments || [];
      if (s.length && s[s.length - 1].end_ms > last) last = s[s.length - 1].end_ms;
    }
    clock = live ? nowMS : (last ? Math.max(from, last - 5000) : (first || from));
    paintTimeline();
    seek(clock, false);
  }

  function segAt(lensID, ms) {
    const segs = (data.get(lensID) || {}).segments || [];
    for (const s of segs) if (ms >= s.start_ms && ms < s.end_ms) return s;
    return null;
  }

  // A transcoded rendition is rebased to zero at the requested offset, so the
  // element's currentTime is already "seconds since clock". A direct H.264
  // segment keeps its own timeline and has to be seeked inside the element.
  function paneURL(seg, offsetSec) {
    const base = mediaURL("/media/" + seg.id);
    if (seg.codec === "h264") return { url: base, seek: offsetSec, baseMS: seg.start_ms };
    return {
      url: base + "&codec=h264&h=720&from=" + Math.max(0, offsetSec).toFixed(2),
      seek: 0,
      baseMS: seg.start_ms + offsetSec * 1000,
    };
  }

  function seek(ms, autoplay = playing) {
    clock = Math.max(dayStartMS(), Math.min(dayStartMS() + DAY_MS - 1000, ms));
    for (const [id, p] of panes) {
      const seg = segAt(id, clock);
      const state = p.el.querySelector("[data-state]");
      if (!seg) {
        p.video.pause();
        p.video.removeAttribute("src");
        p.video.load();
        p.segId = -1;
        p.hasSeg = false;
        p.el.classList.add("off");
        // The pane used to go black and say nothing: the "no recording here"
        // line shipped with the class that hides it, so a lens that is not
        // recording (or has no footage at this instant) looked like a failure.
        const off = p.el.querySelector(".sync-off");
        if (off) off.classList.remove("hide");
        state.textContent = "没有录像";
        continue;
      }
      p.el.classList.remove("off");
      const offMsg = p.el.querySelector(".sync-off");
      if (offMsg) offMsg.classList.add("hide");
      const offset = Math.max(0, (clock - seg.start_ms) / 1000);
      const { url, seek: at, baseMS } = paneURL(seg, offset);
      p.segId = seg.id;
      p.baseMS = baseMS;
      p.hasSeg = true;
      p.video.src = url;
      p.video.playbackRate = speed;
      if (at > 0) p.video.currentTime = at;
      state.textContent = `${fmtHM(seg.start_ms)}–${fmtHM(seg.end_ms)}`;
      if (autoplay) p.video.play().catch(() => {});
      else p.video.pause();
    }
    updateClock();
    paintTimeline();
  }

  function setPlaying(on) {
    playing = on;
    $("syPlay").innerHTML = on ? `${icon("pause")}暂停` : `${icon("play")}播放`;
    for (const [, p] of panes) {
      if (!p.hasSeg) continue;
      if (on) p.video.play().catch(() => {});
      else p.video.pause();
    }
    if (on) { last = 0; }
  }

  // Seconds matter here: two panes drifting by a second is exactly what this
  // view is for, so the header shows HH:MM:SS rather than the minute-only fmtHM.
  const pad2 = (n) => String(n).padStart(2, "0");
  function clockText(ms) {
    const d = new Date(ms);
    return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
  }
  function updateClock() {
    $("syClock").textContent = clockText(clock) + (playing ? "" : " · 暂停");
  }

  // One clock, advanced from real elapsed time. Panes follow it; when a pane's
  // own media clock drifts more than DRIFT_MS (tab throttling, a slow start),
  // it is re-seeked rather than left behind.
  function tick(ts) {
    if (!last) last = ts;
    const dt = Math.min(500, ts - last);
    last = ts;
    if (playing) {
      clock += dt * speed;
      if (clock >= dayStartMS() + DAY_MS) { setPlaying(false); clock = dayStartMS() + DAY_MS - 1000; }
      for (const [id, p] of panes) {
        if (!p.hasSeg) {
          const seg = segAt(id, clock);
          if (seg) seek(clock, true);
          continue;
        }
        const wall = p.baseMS + p.video.currentTime * 1000;
        if (Math.abs(wall - clock) > DRIFT_MS) {
          const seg = segAt(id, clock);
          if (!seg) { seek(clock, true); break; }
          const offset = Math.max(0, (clock - seg.start_ms) / 1000);
          const { url, seek: at, baseMS } = paneURL(seg, offset);
          p.segId = seg.id;
          p.baseMS = baseMS;
          p.video.src = url;
          p.video.playbackRate = speed;
          if (at > 0) p.video.currentTime = at;
          p.video.play().catch(() => {});
        }
      }
      updateClock();
      paintTimeline();
    }
    raf = requestAnimationFrame(tick);
  }

  function paintTimeline() {
    const cv = $("syCanvas");
    if (!cv) return;
    const dpr = window.devicePixelRatio || 1;
    const w = cv.clientWidth || 800;
    const rows = [...panes.keys()];
    // A fixed row height keeps the strip compact; deriving it from clientHeight
    // fed the canvas its own previous height and made the rows grow every frame.
    const rowH = 34;
    cv.style.height = `${Math.max(1, rows.length) * rowH}px`;
    cv.width = Math.round(w * dpr);
    cv.height = Math.round(rowH * Math.max(1, rows.length) * dpr);
    const g = cv.getContext("2d");
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, rowH * Math.max(1, rows.length));
    const from = dayStartMS();
    const xOf = (ms) => ((ms - from) / DAY_MS) * w;

    rows.forEach((id, i) => {
      const y = i * rowH;
      g.fillStyle = "#161d27";
      g.fillRect(0, y + 2, w, rowH - 4);
      const { segments = [], events = [] } = data.get(id) || {};
      for (const s of segments) {
        g.fillStyle = "#2f81f7";
        g.fillRect(xOf(s.start_ms), y + rowH * 0.42, Math.max(1, xOf(s.end_ms) - xOf(s.start_ms)), Math.max(3, rowH * 0.26));
      }
      for (const e of events) {
        g.fillStyle = colorOf(e.type);
        g.fillRect(xOf(e.start_ms), y + 3, Math.max(1, 2), Math.max(2, rowH * 0.3));
      }
    });

    const x = xOf(clock);
    g.strokeStyle = "#e7edf5";
    g.lineWidth = 1;
    g.beginPath();
    g.moveTo(x + 0.5, 0);
    g.lineTo(x + 0.5, rowH * Math.max(1, rows.length));
    g.stroke();

    // hour ticks
    g.fillStyle = "#5b6675";
    g.font = "10px system-ui";
    for (let h = 0; h <= 24; h += 3) {
      const hx = xOf(from + h * 3600e3);
      g.fillRect(hx, 0, 1, rowH * Math.max(1, rows.length));
      if (h < 24) g.fillText(String(h).padStart(2, "0") + ":00", Math.min(w - 26, hx + 2), rowH * Math.max(1, rows.length) - 2);
    }
  }

  function nextEvent() {
    let best = 0;
    for (const [, p] of panes) {
      const evs = (data.get(p.el.dataset.lens) || {}).events || [];
      for (const e of evs) if (e.start_ms > clock + 500 && (!best || e.start_ms < best)) best = e.start_ms;
    }
    if (!best) { toast("当天后面没有事件了", "warn"); return; }
    seek(best - 2000, playing);
  }

  $("syLenses").onclick = (e) => {
    const b = e.target.closest("[data-lens]");
    if (!b) return;
    const id = b.dataset.lens;
    if (picked.has(id)) {
      if (picked.size === 1) { toast("至少留一路", "warn"); return; }
      picked.delete(id);
    } else {
      if (picked.size >= MAX_PANES) { toast(`最多同时看 ${MAX_PANES} 路`, "warn"); return; }
      picked.add(id);
    }
    renderChips();
    renderPanes();
    loadDay();
  };
  $("syPlay").onclick = () => {
    if (!playing && ![...panes.values()].some((p) => p.hasSeg)) { seek(clock, true); }
    setPlaying(!playing);
  };
  $("syBack").onclick = () => seek(clock - 10000, playing);
  $("syFwd").onclick = () => seek(clock + 10000, playing);
  $("sySpeed").onchange = (e) => {
    speed = Number(e.target.value) || 1;
    for (const [, p] of panes) p.video.playbackRate = speed;
  };
  $("syNext").onclick = nextEvent;
  $("syDate").onchange = (e) => { day = normDay(e.target.value) || day; loadDay(); };
  $("syPrevDay").onclick = () => { day = dayKey(dayStartMS() - 12 * 3600e3); $("syDate").value = day; loadDay(); };
  $("syNextDay").onclick = () => { day = dayKey(dayStartMS() + DAY_MS + 12 * 3600e3); $("syDate").value = day; loadDay(); };
  $("syToday").onclick = () => { day = dayKey(Date.now()); $("syDate").value = day; loadDay(); };
  // KJ-UI-R17-003: the same 单镜头/多镜头 switch as the playback page, so the two
  // views read as one feature. #/sync and #/playback both stay valid.
  const modeSeg = $("syMode");
  if (modeSeg) modeSeg.onclick = (e) => {
    const b = e.target.closest("button[data-mode]");
    if (!b || b.dataset.mode === "multi") return;
    location.hash = "#/playback?day=" + encodeURIComponent(day);
  };

  $("syCanvas").addEventListener("click", (e) => {
    const cv = e.currentTarget;
    const r = cv.getBoundingClientRect();
    const ms = dayStartMS() + ((e.clientX - r.left) / r.width) * DAY_MS;
    seek(ms, playing);
  });

  renderChips();
  renderPanes();
  await loadDay();
  raf = requestAnimationFrame(tick);

  return () => {
    cancelAnimationFrame(raf);
    for (const [, p] of panes) { p.video.pause(); p.video.removeAttribute("src"); }
  };
}
