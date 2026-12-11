// views/playback.js — day timeline + seamless segment playback.

import { api, mediaURL, download, downloadStream } from "../api.js";
import { S, lensList } from "../store.js";
import { esc, fmtB, fmtDur, fmtHM, fmtHMS, labelOf, colorOf, dayStart, dayKey, pad, TYPE_LABEL } from "../util.js";
import { confirmDialog, modal, toast, empty, icon } from "../ui.js";
import { DualVideo, snapshot, supportsHEVC } from "../player.js";
import { Timeline } from "../timeline.js";
import { navigate } from "../router.js";

const SPEEDS = [0.5, 1, 2, 4, 8, 16];
const GAP_JOIN = 5e3;      // segments closer than this play through
const GAP_SKIP = 5 * 60e3;  // beyond this ask before jumping

export async function render(root, query = {}) {
  const lenses = lensList();
  if (!lenses.length) {
    root.innerHTML = `<div class="empty">还没有镜头可以回放。</div>`;
    return;
  }

  const today = new Date();
  // Deep links may carry "2026-12-1" (locale text) or an empty value; the date
  // input and dayStart() both need zero-padded YYYY-MM-DD.
  const normDay = (s) => {
    const m = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(String(s ?? "").trim());
    return m ? `${m[1]}-${pad(m[2])}-${pad(m[3])}` : "";
  };
  let day = normDay(query.day) || dayKey(today.getTime());
  let lens = query.lens && lenses.find((l) => l.id === query.lens) ? query.lens : lenses[0].id;
  let segments = [];
  let events = [];
  let idx = -1;           // playing segment index
  let speed = 1;
  let loop = false;
  let autoNext = true;
  let cursorMS = 0;
  let clockBase = 0;      // wall-clock ms that maps to video.currentTime === 0
  let seekMS = Number(query.t) || 0;
  let selected = new Set();   // segment ids ticked in the list, for bulk delete
  let selRange = null;        // timeline drag selection, drives the export range
  let frameDur = 1 / 25;      // measured from requestVideoFrameCallback when available
  let pane = "segs";          // which lower pane is visible: segs | detect
  let detTypes = new Set();   // empty = every type
  let detItems = [];          // event rows for the index list, oldest first
  let detPoints = [];         // histogram buckets for the ribbon
  let detLoading = false;
  // Preview band under the timeline: one JPEG of `stripCols` cells spanning the
  // day, fetched once per day/lens and cached by the server for 30 minutes.
  let stripFrom = 0;
  let stripTo = 0;
  const stripCols = 12;

  // Declared before the HTML because the control bar renders the quality menu.
  // h=0 means "original": no transcode, which only works when the browser can
  // decode HEVC and the link is fast enough for a full-quality segment.
  const QUALITIES = [
    { h: 480, label: "480p 省流" },
    { h: 720, label: "720p（默认）" },
    { h: 1080, label: "1080p" },
    { h: 0, label: "原画 HEVC" },
  ];
  let playHeight = Number(localStorage.getItem("kanjia_play_height") ?? ((S.cfg && S.cfg.playback_height) || 720));

  root.innerHTML = `
    <div class="page-head">
      <div><h2>回放</h2><p class="sub">按天回看；时间轴拖选一段可直接导出，空格播放，<kbd>,</kbd>/<kbd>.</kbd> 逐帧。</p></div>
      <div class="page-actions">
        <span class="badge" id="pbHeadDay">${esc(day)}</span>
        <button class="btn sm subtle" id="pbHeadToday">${icon("refresh")}回到今天</button>
      </div>
    </div>
    <div class="pb">
      <aside class="pb-side">
        <section>
          <h4>镜头</h4>
          <div id="pbLenses"></div>
        </section>
        <section>
          <h4>日期</h4>
          <div class="daystrip" id="pbDays"></div>
          <div class="row tight">
            <input type="date" id="pbDate" value="${day}" style="flex:1">
            <button class="btn sm icon" id="pbPrev" title="前一天" aria-label="前一天">${icon("prev")}</button>
            <button class="btn sm icon" id="pbNext" title="后一天" aria-label="后一天">${icon("next")}</button>
          </div>
        </section>
        <section>
          <h4>当天</h4>
          <div id="pbSummary" class="dim"></div>
        </section>
      </aside>

      <div class="pb-main">
        <div class="pb-player">
          <div class="pb-stage" id="pbStage">
            <video id="pbA" playsinline muted></video>
            <video id="pbB" playsinline muted></video>
            <div class="pb-empty" id="pbEmpty">选择时间轴上的位置开始播放</div>
            <div class="pb-buf hide" id="pbBuf"><span class="spin"></span>缓冲中…</div>
          </div>
          <div class="pctl">
            <button class="btn sm" id="pbPlay" title="播放/暂停（空格）">${icon("play")}播放</button>
            <button class="btn sm" id="pbMute" title="声音（M）">${icon("volume")}静音</button>
            <button class="btn sm icon" id="pbBack" title="后退 10 秒" aria-label="后退 10 秒">${icon("stepback")}</button>
            <button class="btn sm icon" id="pbFwd" title="前进 10 秒" aria-label="前进 10 秒">${icon("stepfwd")}</button>
            <span class="time" id="pbClock">--:--:--</span>
            <select id="pbSpeed" title="播放速度">
              ${SPEEDS.map((s) => `<option value="${s}" ${s === 1 ? "selected" : ""}>${s}×</option>`).join("")}
            </select>
            <span class="grow"></span>
            <button class="btn sm subtle pctl-morebtn" id="pbMore" aria-expanded="false" aria-controls="pbMorePanel" title="更多播放操作">更多</button>
            <span class="pctl-more" id="pbMorePanel">
              <button class="btn sm" id="pbFrameBack" title="上一帧（,）">‹帧</button>
              <button class="btn sm" id="pbFrameFwd" title="下一帧（.）">帧›</button>
              <button class="btn sm" id="pbPrevSeg" title="上一段">${icon("prev")}上一段</button>
              <button class="btn sm" id="pbNextSeg" title="下一段">下一段${icon("next")}</button>
              <select id="pbQual" title="回放画质">
                ${QUALITIES.map((q) => `<option value="${q.h}" ${q.h === playHeight ? "selected" : ""}>${q.label}</option>`).join("")}
              </select>
              <button class="btn sm" id="pbLoop" title="循环当前段">${icon("refresh")}循环</button>
              <button class="btn sm subtle" id="pbSnap" title="抓拍当前帧">${icon("snap")}抓拍</button>
              <button class="btn sm subtle" id="pbSave" title="下载当前段">${icon("download")}下载</button>
            </span>
            <button class="btn sm subtle" id="pbExport" title="导出时间轴选区（未选则导出当天）">${icon("export")}导出</button>
            <button class="btn sm icon" id="pbFs" title="全屏" aria-label="全屏">${icon("expand")}</button>
          </div>
        </div>

        <div class="tl-wrap">
          <div class="tl-head">
            <span id="pbRange" class="mono"></span>
            <button class="btn sm ghost" id="pbZoomDay">全天</button>
            <button class="btn sm ghost" id="pbZoomHour">1 小时</button>
            <span class="grow"></span>
            <label class="inline fs-12"><input type="checkbox" id="pbAuto" checked> 自动连播</label>
            <button class="btn sm ghost" id="pbNow">→ 最新</button>
          </div>
          <canvas class="tl-canvas" id="pbTl"></canvas>
          <div class="tl-strip" id="pbStripWrap">
            <img class="tl-strip-img hide" id="pbStrip" alt="">
            <div class="tl-strip-empty" id="pbStripHint">缩略图加载中…</div>
            <div class="tl-strip-cursor hide" id="pbStripCursor"></div>
            <div class="tl-strip-tip hide" id="pbStripTip"></div>
          </div>
          <div class="tl-legend">
            <span><i style="background:#2f81f7"></i>录像</span>
            <span><i style="background:${colorOf("person")}"></i>人</span>
            <span><i style="background:${colorOf("motion")}"></i>移动</span>
            <span class="faint">滚轮缩放 · 拖动选择 · 双击全天</span>
          </div>
        </div>

        <div class="row">
          <div class="seg" id="pbTabs">
            <button data-tab="segs" class="on">录像段</button>
            <button data-tab="detect">检测索引</button>
          </div>
          <span class="sub" id="pbSegCount"></span>
          <span class="grow"></span>
          <button class="btn sm ghost" id="pbToggleList">显示列表</button>
        </div>
        <div id="pbPaneSegs">
          <div class="pb-list hide" id="pbList"></div>
          <div class="pb-sel hide" id="pbSelBar">
            <span id="pbSelInfo"></span>
            <span class="grow"></span>
            <button class="btn sm ghost" id="pbSelClear">清除选择</button>
            <button class="btn sm danger" id="pbSelDel">批量删除</button>
          </div>
        </div>
        <div id="pbPaneDetect" class="hide">
          <div class="det-bar">
            <div class="chips" id="pbDetTypes"></div>
            <span class="grow"></span>
            <span class="faint fs-12" id="pbDetInfo">加载中…</span>
          </div>
          <canvas id="pbDetStrip" class="det-strip" height="44"></canvas>
          <div class="det-list" id="pbDetList"></div>
        </div>
      </div>
    </div>`;

  const $ = (id) => root.querySelector("#" + id);
  const dual = new DualVideo($("pbA"), $("pbB"));
  const setPlay = (on) => { $("pbPlay").innerHTML = on ? icon("pause") + "暂停" : icon("play") + "播放"; };
  const showBuf = (on) => { const n = $("pbBuf"); if (n) n.classList.toggle("hide", !on); };

  // Recordings carry the camera's sound since v0.27. Browsers refuse to start
  // playback with sound, so the page opens muted and remembers the choice.
  let pbMuted = localStorage.getItem("kanjia_pb_muted") !== "0";
  const setMuted = (on) => {
    pbMuted = on;
    localStorage.setItem("kanjia_pb_muted", on ? "1" : "0");
    for (const id of ["pbA", "pbB"]) $(id).muted = on;
    $("pbMute").innerHTML = icon("volume") + (on ? "静音" : "有声");
  };
  setMuted(pbMuted);

  ["pbA", "pbB"].forEach((id) => {
    const v = $(id);
    v.addEventListener("waiting", () => { if (v === dual.current) showBuf(true); });
    v.addEventListener("playing", () => showBuf(false));
    v.addEventListener("canplay", () => { if (v === dual.current) showBuf(false); });
    v.addEventListener("error", () => showBuf(false));
    // Preloading the first segment paints a frame before the user presses play;
    // keeping the hint on top of it looks like a rendering bug. Either element
    // may be the one holding that frame.
    v.addEventListener("loadeddata", () => {
      if (v.videoWidth) $("pbEmpty").classList.add("hide");
    });
  });
  const tl = new Timeline($("pbTl"), {
    onSeek: (t) => startAt(t),
    onSelect: (a, b) => { selRange = { from: a, to: b }; startAt(a, b); },
    onHover: (t) => hoverStrip(t),
    onZoom: (from, to) => {
      $("pbRange").textContent = rangeLabel(from, to);
    },
  });
  $("pbTl").addEventListener("pointerleave", () => {
    $("pbStripCursor").classList.add("hide");
    $("pbStripTip").classList.add("hide");
  });

  // "00:00 – 00:00" reads like a bug; a full-day view names the day instead.
  const rangeLabel = (a, b) => (b - a >= 20 * 3600e3 ? `${day} 全天` : `${fmtHM(a)} – ${fmtHM(b)}`);
  function renderLenses() {
    $("pbLenses").innerHTML = lenses.map((l) => `
      <div class="lens-item ${l.id === lens ? "on" : ""}" data-lens="${esc(l.id)}">
        <span class="dot ${l.lens.record ? "on" : ""}"></span>
        <span>${esc(l.name)}</span>
      </div>`).join("");
    $("pbLenses").querySelectorAll("[data-lens]").forEach((n) => n.addEventListener("click", () => {
      lens = n.dataset.lens;
      renderLenses();
      loadDay();
    }));
  }

  function renderDays() {
    const base = dayStart(day);
    const days = [];
    for (let i = 6; i >= 0; i--) {
      const d = new Date(base - i * 86400e3);
      days.push({ key: dayKey(d.getTime()), label: `${d.getMonth() + 1}/${d.getDate()}`, wd: "日一二三四五六"[d.getDay()] });
    }
    $("pbDays").innerHTML = days.map((d) => `
      <button data-day="${d.key}" class="${d.key === day ? "on" : ""}">${d.wd}<b>${d.label}</b></button>`).join("");
    $("pbDays").querySelectorAll("[data-day]").forEach((b) => b.addEventListener("click", () => {
      day = b.dataset.day;
      $("pbDate").value = day;
      renderDays();
      loadDay();
    }));
  }

  async function loadDay() {
    const from = dayStart(day), to = from + 86400e3;
    selected.clear();
    selRange = null;
    $("pbSummary").textContent = "加载中…";
    try {
      const [recs, evs] = await Promise.all([
        api(`/api/recordings?lens=${encodeURIComponent(lens)}&from=${from}&to=${to}&limit=2000`),
        api(`/api/events?lens=${encodeURIComponent(lens)}&from=${from}&to=${to}&limit=500`).catch(() => ({ events: [] })),
      ]);
      segments = (recs.segments || []).slice().sort((a, b) => a.start_ms - b.start_ms);
      events = evs.events || [];
    } catch (e) {
      toast(e.message, "err");
      segments = []; events = [];
    }
    const bytes = segments.reduce((s, x) => s + (x.bytes || 0), 0);
    const dayName = (lenses.find((l) => l.id === lens) || {}).name || lens;
    $("pbSummary").innerHTML = `<div class="kv tight-kv">
      <dt>镜头</dt><dd>${esc(dayName)}</dd>
      <dt>录像</dt><dd class="num">${segments.length} 段 · ${fmtB(bytes)}</dd>
      <dt>事件</dt><dd class="num">${events.length} 条</dd>
    </div>`;
    $("pbSegCount").textContent = `${segments.length} 段`;
    const hd = $("pbHeadDay");
    if (hd) hd.textContent = `${dayName} · ${day}`;
    tl.day = { from, to };
    tl.setData(segments, events);
    tl.setView(from, to);
    $("pbRange").textContent = rangeLabel(from, to);
    idx = -1;
    $("pbEmpty").classList.remove("hide");
    $("pbEmpty").textContent = segments.length ? "选择时间轴上的位置开始播放" : "这一天没有录像";
    renderList();
    detItems = [];
    detPoints = [];
    loadStrip(from, to);
    if (pane === "detect") loadDetections();
    // Warm the first segment while the user is still picking a spot: the server
    // starts its transcode on demand, so having the element already buffering
    // removes most of the perceived start-up delay.
    if (segments.length) {
      const first = segments[0];
      dual.preload(segURL(first, 0), first.start_ms);
      // Park the clock on the first segment so it does not read --:--:-- while
      // the page sits idle waiting for a click.
      $("pbClock").textContent = fmtHMS(first.start_ms);
    }
    if (seekMS) { const t = seekMS; seekMS = 0; startAt(t); }
  }

  // The strip answers "what is in this day" before the user clicks: twelve
  // frames across 24 h, drawn as one JPEG. It costs the server a dozen ffmpeg
  // seeks the first time and nothing afterwards, so it is fetched per day
  // rather than per hover.
  function loadStrip(from, to) {
    stripFrom = from;
    stripTo = to;
    const img = $("pbStrip");
    const hint = $("pbStripHint");
    img.classList.add("hide");
    hint.classList.remove("hide");
    if (!segments.length) {
      hint.textContent = "这一天没有录像";
      return;
    }
    hint.textContent = "缩略图加载中…";
    const url = mediaURL(
      `/api/thumbs/strip?lens=${encodeURIComponent(lens)}&from=${from}&to=${to}&cols=${stripCols}`
    );
    // A detached Image keeps a failed request from leaving a broken icon in
    // the band; only a load that still matches the current day is painted.
    const probe = new Image();
    probe.onload = () => {
      if (stripFrom !== from || stripTo !== to) return;
      img.src = probe.src;
      img.classList.remove("hide");
      hint.classList.add("hide");
    };
    probe.onerror = () => {
      if (stripFrom !== from || stripTo !== to) return;
      hint.textContent = "这一天没有可用的缩略图";
    };
    probe.src = url;
  }

  // Hovering the timeline shows which cell the cursor is over and what span it
  // covers — a preview that is two hours wide is still enough to tell daylight
  // from IR, or a car from an empty yard.
  function hoverStrip(t) {
    const cursor = $("pbStripCursor");
    const tip = $("pbStripTip");
    if (!stripTo || stripTo <= stripFrom) return;
    const frac = Math.min(1, Math.max(0, (t - stripFrom) / (stripTo - stripFrom)));
    cursor.style.left = `calc(${(frac * 100).toFixed(3)}% - 1px)`;
    cursor.classList.remove("hide");
    const cellMS = (stripTo - stripFrom) / stripCols;
    const i = Math.min(stripCols - 1, Math.floor(frac * stripCols));
    const a = stripFrom + i * cellMS;
    tip.textContent = `${fmtHMS(a)} – ${fmtHMS(a + cellMS)}`;
    // Keep the label inside the band: at the far right it would hang off.
    tip.style.left = `${Math.min(86, Math.max(0, frac * 100 - 6)).toFixed(2)}%`;
    tip.classList.remove("hide");
  }

  function renderList() {
    const box = $("pbList");
    box.innerHTML = segments.length ? `<table><thead><tr>
        <th style="width:34px"><input type="checkbox" id="pbAll" title="全选当天" ${selected.size && selected.size === segments.length ? "checked" : ""}></th>
        <th>开始</th><th>时长</th><th>大小</th><th>分辨率</th><th></th></tr></thead><tbody>
      ${segments.map((s, i) => `<tr class="${selected.has(s.id) ? "sel" : ""}">
        <td><input type="checkbox" data-pick="${s.id}" ${selected.has(s.id) ? "checked" : ""}></td>
        <td>${fmtHM(s.start_ms)}</td><td>${fmtDur(s.end_ms - s.start_ms)}</td><td>${fmtB(s.bytes)}</td>
        <td>${s.width}×${s.height} ${esc(s.codec)}</td>
        <td style="text-align:right"><button class="btn sm" data-play="${i}">播放</button>
          <a class="btn sm ghost" href="${mediaURL("/media/" + s.id)}" download>下载</a>
          <button class="btn sm danger" data-del="${s.id}">删除</button></td></tr>`).join("")}
      </tbody></table>` : empty("这一天没有录像");

    box.querySelectorAll("[data-play]").forEach((b) => b.addEventListener("click", () => {
      const s = segments[Number(b.dataset.play)];
      startAt(s.start_ms);
    }));
    box.querySelectorAll("[data-del]").forEach((b) => b.addEventListener("click", async () => {
      const ok = await confirmDialog({ title: "删除录像段", text: "文件会立即从磁盘删除，无法恢复。", danger: true, okText: "删除" });
      if (!ok) return;
      try {
        await api("/api/recordings/" + b.dataset.del, { method: "DELETE" });
        toast("已删除", "ok");
        loadDay();
      } catch (e) { toast(e.message, "err"); }
    }));
    box.querySelectorAll("[data-pick]").forEach((cb) => cb.addEventListener("change", () => {
      const id = Number(cb.dataset.pick);
      if (cb.checked) selected.add(id); else selected.delete(id);
      cb.closest("tr")?.classList.toggle("sel", cb.checked);
      updateSelBar();
    }));
    const all = box.querySelector("#pbAll");
    if (all) all.addEventListener("change", () => {
      selected.clear();
      if (all.checked) segments.forEach((s) => selected.add(s.id));
      box.querySelectorAll("[data-pick]").forEach((cb) => { cb.checked = all.checked; cb.closest("tr")?.classList.toggle("sel", all.checked); });
      updateSelBar();
    });
    updateSelBar();
  }

  // Bulk removal: a month of motion-only nights is hundreds of segments, and
  // deleting them one dialog at a time is the kind of detail that makes the
  // page feel unfinished.
  function updateSelBar() {
    const bar = $("pbSelBar");
    const n = selected.size;
    bar.classList.toggle("hide", n === 0);
    if (!n) return;
    let bytes = 0, dur = 0;
    for (const s of segments) {
      if (selected.has(s.id)) { bytes += s.bytes || 0; dur += s.end_ms - s.start_ms; }
    }
    $("pbSelInfo").textContent = `已选 ${n} 段 · ${fmtB(bytes)} · ${fmtDur(dur)}`;
  }

  // ---- detection index -------------------------------------------------
  // The ribbon answers "when was something happening today" without replaying
  // the day: 5-minute buckets from /api/detections, stacked by type, plus a
  // thumbnail list that jumps straight to the moment.

  function setPane(p) {
    pane = p;
    $("pbTabs").querySelectorAll("[data-tab]").forEach((b) => b.classList.toggle("on", b.dataset.tab === p));
    $("pbPaneSegs").classList.toggle("hide", p !== "segs");
    $("pbPaneDetect").classList.toggle("hide", p !== "detect");
    $("pbToggleList").classList.toggle("hide", p !== "segs");
    if (p === "detect") loadDetections();
  }

  function renderDetChips() {
    const box = $("pbDetTypes");
    box.innerHTML = Object.keys(TYPE_LABEL).map((t) => `
      <button class="chip-btn ${detTypes.has(t) ? "on" : ""}" data-det-type="${t}">
        <i class="det-dot" style="background:${colorOf(t)}"></i>${labelOf(t)}</button>`).join("");
    box.querySelectorAll("[data-det-type]").forEach((b) => {
      b.onclick = () => {
        const t = b.dataset.detType;
        if (detTypes.has(t)) detTypes.delete(t); else detTypes.add(t);
        b.classList.toggle("on");
        loadDetections();
      };
    });
  }

  async function loadDetections() {
    if (detLoading) return;
    detLoading = true;
    $("pbDetInfo").textContent = "加载中…";
    const from = dayStart(day), to = from + 86400e3;
    const types = [...detTypes].join(",");
    const qs = `/api/detections?lens=${encodeURIComponent(lens)}&from=${from}&to=${to}&bucket=5m&limit=200${types ? `&types=${encodeURIComponent(types)}` : ""}`;
    try {
      const r = await api(qs);
      detPoints = r.points || [];
      detItems = (r.items || []).slice().sort((a, b) => a.start_ms - b.start_ms);
      renderDetChips();
      drawDetStrip();
      renderDetList();
      $("pbDetInfo").textContent = detItems.length
        ? `${r.total} 次检测 · ${detItems.length} 条可跳转`
        : "这一天没有检测记录";
    } catch (e) {
      $("pbDetInfo").textContent = e.message;
    }
    detLoading = false;
  }

  function drawDetStrip() {
    const c = $("pbDetStrip");
    if (!c) return;
    const w = c.clientWidth || 600, h = 44;
    const dpr = window.devicePixelRatio || 1;
    c.width = Math.round(w * dpr);
    c.height = Math.round(h * dpr);
    const g = c.getContext("2d");
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    const from = dayStart(day), span = 86400e3;
    g.fillStyle = "rgba(255,255,255,.04)";
    g.fillRect(0, 0, w, h);
    // 6-hour grid so the ribbon can be read without the axis below it.
    g.strokeStyle = "rgba(255,255,255,.08)";
    for (let i = 1; i < 4; i++) {
      const x = Math.round((w * i) / 4) + 0.5;
      g.beginPath(); g.moveTo(x, 0); g.lineTo(x, h); g.stroke();
    }
    const sums = new Map();
    for (const p of detPoints) {
      const k = p.ms;
      if (!sums.has(k)) sums.set(k, {});
      const m = sums.get(k);
      m[p.type] = (m[p.type] || 0) + p.count;
    }
    const buckets = [...sums.keys()].sort((a, b) => a - b);
    let max = 1;
    for (const k of buckets) {
      let t = 0;
      for (const v of Object.values(sums.get(k))) t += v;
      if (t > max) max = t;
    }
    const bw = Math.max(1, Math.ceil((5 * 60e3 / span) * w));
    for (const k of buckets) {
      const x = ((k - from) / span) * w;
      let y = h;
      for (const [t, n] of Object.entries(sums.get(k))) {
        const bh = Math.max(1, (n / max) * (h - 4));
        g.fillStyle = colorOf(t);
        g.fillRect(x, y - bh, bw, bh);
        y -= bh;
      }
    }
    if (clockBase >= from && clockBase < from + span) {
      const x = Math.round(((clockBase - from) / span) * w) + 0.5;
      g.strokeStyle = "#e7edf5";
      g.beginPath(); g.moveTo(x, 0); g.lineTo(x, h); g.stroke();
    }
  }

  function renderDetList() {
    const box = $("pbDetList");
    if (!detItems.length) {
      box.innerHTML = empty("没有检测记录，先确认该镜头的运动或 AI 检测是开着的");
      return;
    }
    box.innerHTML = detItems.slice().reverse().map((e) => `
      <div class="det-item" data-det="${e.id}">
        <img class="det-thumb" loading="lazy" src="${mediaURL(`/api/events/${e.id}/thumb`)}" alt="">
        <div class="det-main">
          <div class="row tight">
            <span class="badge" style="border-color:${colorOf(e.type)}"><i class="det-dot" style="background:${colorOf(e.type)}"></i>${labelOf(e.type)}</span>
            <b class="mono">${fmtHMS(e.start_ms)}</b>
            <span class="faint fs-12">${fmtDur(e.end_ms - e.start_ms)}</span>
            ${e.score ? `<span class="faint fs-12">${Math.round(e.score * 100)}%</span>` : ""}
          </div>
          <div class="det-sub faint fs-12">${e.has_person ? "含人" : ""}${e.clip_path ? " · 有切片" : ""}</div>
        </div>
        <button class="btn sm" data-det-play="${e.id}">播放</button>
      </div>`).join("");
    const jump = (id) => {
      const e = detItems.find((x) => x.id === id);
      if (e) jumpToDetection(e);
    };
    box.querySelectorAll("[data-det]").forEach((n) => { n.onclick = () => jump(Number(n.dataset.det)); });
    box.querySelectorAll("[data-det-play]").forEach((b) => {
      b.onclick = (ev) => { ev.stopPropagation(); jump(Number(b.dataset.detPlay)); };
    });
  }

  // Start a couple of seconds early: a person is usually already in frame when
  // the detector fires, and landing exactly on start_ms cuts that away.
  function jumpToDetection(e) {
    const target = Math.max(e.start_ms - 3000, (segments[0] || {}).start_ms || 0);
    startAt(target);
    tl.setCursor(e.start_ms);
  }

  function stepDetection(dir) {
    if (!detItems.length) { toast("没有检测记录", "warn"); return; }
    const now = clockBase + (dual.current ? dual.current.currentTime * 1000 : 0);
    let pick = null;
    if (dir > 0) pick = detItems.find((e) => e.start_ms > now + 500);
    else pick = [...detItems].reverse().find((e) => e.start_ms < now - 1500);
    if (!pick) { toast(dir > 0 ? "已经是最后一个检测" : "已经是第一个检测", "", 1200); return; }
    jumpToDetection(pick);
  }

  // Recordings are HEVC. Chrome/Firefox only decode that with hardware support,
  // and a 36 MB segment does not fit through a thin link anyway, so playback
  // defaults to a 720p H.264 rendition that the server transcodes on the fly
  // starting at the requested offset. ?h=1080 / hevc keeps the original.
  const segURL = (s, from = 0) => {
    const base = mediaURL("/media/" + s.id);
    // h=0 means "original": no transcode unless the client cannot decode HEVC.
    if (s.codec === "h264") return base;
    if (!playHeight) return base;
    return base + "&codec=h264&h=" + playHeight + "&from=" + Math.max(0, from).toFixed(2);
  };

  function findIndex(ms) {
    for (let i = 0; i < segments.length; i++) {
      if (ms >= segments[i].start_ms && ms <= segments[i].end_ms) return i;
    }
    // next segment that starts after ms
    for (let i = 0; i < segments.length; i++) if (segments[i].start_ms > ms) return i;
    return -1;
  }

  function startAt(ms, endMS, opts) {
    if (!segments.length) return;
    const autoplay = !opts || opts.autoplay !== false;
    let i = findIndex(ms);
    if (i < 0) { toast("该时间之后没有录像", "warn"); return; }
    const s = segments[i];
    const offset = Math.max(0, (ms - s.start_ms) / 1000);
    idx = i;
    cursorMS = ms;
    $("pbEmpty").classList.add("hide");
    // The transcoded stream already starts at the requested offset, so only a
    // direct (H.264) segment needs an in-element seek.
    const seek = s.codec === "h264" || !playHeight ? offset : 0;
    // A direct segment is seeked inside the element, so its timeline already
    // carries the offset. A transcoded response is rebased to zero at the
    // offset the server started from, so the base has to include it.
    clockBase = s.start_ms + (seek > 0 ? 0 : offset * 1000);
    const v = dual.play(segURL(s, offset), seek, { autoplay });
    v.dataset.base = String(clockBase);
    dual.setRate(speed);
    preloadNext();
    updateClock();
    if (autoplay) {
      setPlay(true);
    } else {
      // Frame stepping while paused must not run the stream: any playback that
      // slips through shifts the wall clock away from the frame we asked for.
      v.pause();
      setPlay(false);
    }
    if (endMS) {
      // selection playback: stop at the end of the selected range
      const stopAt = endMS;
      const onTime = () => {
        const now = clockBase + v.currentTime * 1000;
        if (now >= stopAt) {
          v.pause();
          v.removeEventListener("timeupdate", onTime);
          setPlay(false);
        }
      };
      v.addEventListener("timeupdate", onTime);
    }
  }

  function preloadNext() {
    const next = segments[idx + 1];
    if (!next) return;
    dual.preload(segURL(next, 0), next.start_ms);
  }

  function playIndex(i) {
    if (i < 0 || i >= segments.length) return;
    startAt(segments[i].start_ms);
  }

  dual.onEnded = () => {
    const cur = segments[idx];
    const next = segments[idx + 1];
    if (loop && cur) { startAt(cur.start_ms); return; }
    if (!next) { setPlay(false); $("pbEmpty").classList.remove("hide"); $("pbEmpty").textContent = "当天录像已结束"; return; }
    if (!autoNext) { setPlay(false); return; }
    const gap = next.start_ms - (cur ? cur.end_ms : Date.now());
    if (gap > GAP_SKIP) {
      $("pbEmpty").classList.remove("hide");
      $("pbEmpty").innerHTML = `距下一段还有 ${fmtDur(gap)}<br><button class="btn sm" id="pbJump">跳到下一段</button>`;
      const jump = root.querySelector("#pbJump");
      if (jump) jump.onclick = () => playIndex(idx + 1);
      setPlay(false);
      return;
    }
    playIndex(idx + 1);
  };

  function updateClock() {
    const s = segments[idx];
    if (!s) return;
    const v = dual.current;
    const now = clockBase + (v.currentTime || 0) * 1000;
    cursorMS = now;
    $("pbClock").textContent = fmtHMS(now);
    tl.setCursor(now);
  }

  ["pbA", "pbB"].forEach((id) => {
    $(id).addEventListener("timeupdate", () => {
      if (dual.current && dual.current.id === id) updateClock();
    });
  });

  $("pbPlay").onclick = () => {
    const v = dual.current;
    if (!v.src) { startAt(segments[0] ? segments[0].start_ms : Date.now()); return; }
    if (v.paused) { v.play().catch(() => {}); setPlay(true); }
    else { v.pause(); setPlay(false); }
  };
  $("pbMute").onclick = () => setMuted(!pbMuted);
  $("pbBack").onclick = () => seekBy(-10);
  $("pbFwd").onclick = () => seekBy(10);
  $("pbPrevSeg").onclick = () => playIndex(idx - 1);
  $("pbNextSeg").onclick = () => playIndex(idx + 1);
  $("pbSpeed").onchange = (e) => { speed = Number(e.target.value); dual.setRate(speed); };
  $("pbQual").onchange = (e) => {
    let h = Number(e.target.value);
    if (h === 0 && !supportsHEVC()) {
      toast("当前浏览器解码不了 HEVC，已保持 720p 转码", "warn");
      h = 720;
      e.target.value = "720";
    }
    playHeight = h;
    localStorage.setItem("kanjia_play_height", String(h));
    const at = clockBase + (dual.current.currentTime || 0) * 1000;
    if (dual.current.src) startAt(at);
    else toast("画质：" + (h ? h + "p" : "原画"), "", 1200);
  };
  $("pbLoop").onclick = (e) => {
    loop = !loop;
    e.currentTarget.classList.toggle("primary", loop);
    toast(loop ? "循环当前段" : "取消循环", "", 1200);
  };
  $("pbSnap").onclick = () => {
    if (!snapshot(dual.current, `kanjia-${fmtHMS(cursorMS || Date.now()).replace(/:/g, "")}.png`)) toast("画面未就绪", "warn");
  };
  $("pbSave").onclick = () => {
    const s = segments[idx];
    if (!s) return;
    download(`/media/${s.id}`, `kanjia-${s.start_ms}.mp4`).catch((e) => toast(e.message, "err"));
  };
  // Frame stepping needs the real frame interval; rVFC reports mediaTime per
  // presented frame, so the deltas give us 1/fps without trusting any metadata.
  ["pbA", "pbB"].forEach((id) => {
    const v = $(id);
    if (!v.requestVideoFrameCallback) return;
    let lastMT = -1;
    const tick = (now, meta) => {
      if (lastMT >= 0 && meta.mediaTime > lastMT) {
        const d = meta.mediaTime - lastMT;
        if (d > 0.004 && d < 0.2) frameDur = d;
      }
      lastMT = meta.mediaTime;
      v.requestVideoFrameCallback(tick);
    };
    v.requestVideoFrameCallback(tick);
  });
  // A transcoded response is one fragment per request: the element rebases its
  // timeline to the requested offset and often reports seekable [0,0], so an
  // in-element seek snaps to zero. Anything that moves in time asks the server
  // for the new offset instead.
  const isTranscoded = () => /[?&]codec=h264/.test((dual.current && dual.current.currentSrc) || "");
  const canSeekNow = () => {
    const v = dual.current;
    return !!(v && !isTranscoded() && v.seekable && v.seekable.length);
  };
  // clockBase is authoritative: startAt() sets it to the wall-clock time the
  // element's currentTime 0 maps to. The element's dataset can be stale after an
  // A/B swap, so it is only a fallback.
  const baseOf = () => {
    if (clockBase > 0) return clockBase;
    const v = dual.current;
    const b = Number(v && v.dataset ? v.dataset.base : NaN);
    return Number.isFinite(b) && b > 0 ? b : clockBase;
  };
  const seekBy = (deltaSec) => {
    const v = dual.current;
    if (!v || !v.currentSrc) return;
    if (canSeekNow()) {
      v.currentTime = Math.max(0, (v.currentTime || 0) + deltaSec);
      cursorMS = baseOf() + v.currentTime * 1000;
      updateClock();
      return;
    }
    // Step from the time we last asked for, not from the element's own clock:
    // a transcoded fragment starts at its first frame (often +0.05s), so
    // element time drifts from the cursor and steps would cancel out.
    const from = cursorMS || baseOf() + (v.currentTime || 0) * 1000;
    startAt(from + deltaSec * 1000);
  };
  const stepFrame = (dir) => {
    const v = dual.current;
    if (!v || !v.currentSrc) return;
    const wasPaused = v.paused;
    if (canSeekNow()) {
      if (!wasPaused) v.pause();
      const d = v.duration;
      const max = Number.isFinite(d) && d > 0 ? d - 0.001 : Infinity;
      v.currentTime = Math.max(0, Math.min(max, (v.currentTime || 0) + dir * frameDur));
      cursorMS = baseOf() + v.currentTime * 1000;
      setPlay(false);
      updateClock();
      return;
    }
    const from = cursorMS || baseOf() + (v.currentTime || 0) * 1000;
    const target = from + dir * frameDur * 1000;
    startAt(target, undefined, { autoplay: !wasPaused });
    updateClock();
  };
  $("pbFrameBack").onclick = () => stepFrame(-1);
  $("pbFrameFwd").onclick = () => stepFrame(1);
  // Read-only state hook: the acceptance script uses it to measure wall clock
  // across an A/B swap, where the retiring element keeps a stale base.
  window.__pbState = () => ({
    clockBase,
    base: baseOf(),
    cursor: cursorMS,
    cur: dual.current && dual.current.id,
    t: dual.current && dual.current.currentTime,
    src: (dual.current && dual.current.currentSrc || "").slice(-40),
    idx,
    segStart: segments[idx] && segments[idx].start_ms,
    segEnd: segments[idx] && segments[idx].end_ms,
    sel: selRange,
  });
  $("pbExport").onclick = async () => {
    const base = dayStart(day);
    const from = selRange ? Math.max(base, selRange.from) : base;
    const to = selRange ? Math.min(base + 86400e3, selRange.to) : base + 86400e3;
    if (to - from < 1000) { toast("选区太短，先在时间轴上拖一段", "warn"); return; }
    let plan;
    try {
      plan = await api(`/api/export/plan?lens=${encodeURIComponent(lens)}&from=${from}&to=${to}`);
    } catch (e) { toast(e.message, "err"); return; }
    if (!plan.segments) { toast("这个时间段没有录像", "warn"); return; }
    const gaps = (plan.gaps || []).length;
    // A full day starts at 00:00:00 and ends at 00:00:00 of the next one, so
    // the old range read as "nothing selected" while the plan was minutes long.
    const wholeDay = from <= base && to >= base + 86400e3;
    const rangeText = wholeDay ? `全天 ${day}` : `${fmtHMS(from)} – ${fmtHMS(to)}`;
    let text = `${rangeText} · ${fmtDur(plan.duration_ms)}\n${plan.segments} 段 · ${fmtB(plan.bytes)}`;
    if (gaps) text += `\n中间有 ${gaps} 处空隙，导出后会跳帧。`;
    if (plan.truncated) text += `\n段数超过 600，只导出最早的 600 段。`;
    const ok = await confirmDialog({ title: "导出录像", text, okText: "开始导出" });
    if (!ok) return;
    const stem = `kanjia-${lens.replace(/[^A-Za-z0-9]+/g, "-")}-${fmtHMS(from).replace(/:/g, "")}-${fmtHMS(to).replace(/:/g, "")}.mp4`;
    const url = `/api/export?lens=${encodeURIComponent(lens)}&from=${from}&to=${to}`;
    // 导出是流式响应，服务端不发 Content-Length（长度取决于有多少段真有画面），
    // 所以这里只报"已接收多少"，不编造百分比。取消即 abort fetch，服务端写入失败
    // 后会自己结束这次导出。
    const ctl = new AbortController();
    const m = modal({
      title: "导出录像",
      html: `<div class="exp-prog">
        <div class="dim" id="expPhase">正在读取录像…</div>
        <div class="exp-bar"><span id="expBar"></span></div>
        <div class="mono fs-12" id="expBytes">已接收 0 B</div>
        <div class="dim fs-12" style="margin-top:8px">共 ${plan.segments} 段 · 约 ${fmtB(plan.bytes)}${gaps ? ` · ${gaps} 处空隙` : ""}。文件会保存在浏览器默认下载目录。</div>
      </div>`,
      footer: `<button class="btn sm subtle" id="expCancel">取消导出</button>`,
    });
    let cancelled = false;
    const stop = (why) => {
      if (cancelled) return;
      cancelled = true;
      ctl.abort();
      m.close();
      if (why) toast(why, "warn");
    };
    m.foot.querySelector("#expCancel").onclick = () => stop("已取消导出");
    try {
      const got = await downloadStream(url, stem, {
        signal: ctl.signal,
        onProgress: (n, total) => {
          const bar = m.body.querySelector("#expBar");
          const lab = m.body.querySelector("#expBytes");
          if (lab) lab.textContent = total ? `已接收 ${fmtB(n)} / ${fmtB(total)}` : `已接收 ${fmtB(n)}`;
          if (bar && total) bar.style.width = `${Math.min(100, (n / total) * 100)}%`;
          else if (bar) bar.style.width = "100%", bar.classList.add("indet");
        },
      });
      if (cancelled) return;
      m.body.querySelector("#expPhase").textContent = "已保存到下载目录";
      m.foot.querySelector("#expCancel").textContent = "关闭";
      m.foot.querySelector("#expCancel").onclick = () => m.close();
      toast(`导出完成 ${fmtB(got)}`, "ok");
    } catch (e) {
      if (cancelled || e.name === "AbortError") return;
      m.close();
      toast(e.message || "导出失败", "err");
    }
  };
  // 低频控制收进"更多"：手机上原来的控制条会折成四行，把时间轴挤到屏幕外，
  // 而时间轴才是找录像时最常用的东西。桌面端这些按钮仍然全部可见。
  $("pbMore").onclick = () => {
    const open = $("pbMorePanel").classList.toggle("open");
    $("pbMore").setAttribute("aria-expanded", open ? "true" : "false");
  };
  $("pbFs").onclick = () => {
    const stage = $("pbStage");
    if (document.fullscreenElement) document.exitFullscreen();
    else stage.requestFullscreen?.().catch(() => {});
  };
  $("pbZoomDay").onclick = () => tl.setView(tl.day.from, tl.day.to);
  $("pbZoomHour").onclick = () => {
    const center = cursorMS || (tl.day.from + tl.day.to) / 2;
    tl.setView(center - 1800e3, center + 1800e3);
    $("pbRange").textContent = rangeLabel(tl.view.from, tl.view.to);
  };
  $("pbNow").onclick = () => {
    const last = segments[segments.length - 1];
    if (!last) return;
    startAt(last.start_ms + 500);
    tl.setCursor(last.start_ms);
  };
  $("pbAuto").onchange = (e) => { autoNext = e.target.checked; };
  $("pbTabs").onclick = (e) => {
    const b = e.target.closest("[data-tab]");
    if (b) setPane(b.dataset.tab);
  };
  $("pbDetStrip").onclick = (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    const ratio = Math.min(1, Math.max(0, (e.clientX - r.left) / Math.max(1, r.width)));
    startAt(dayStart(day) + ratio * 86400e3);
  };
  const onResize = () => { if (pane === "detect") drawDetStrip(); };
  window.addEventListener("resize", onResize);
  $("pbToggleList").onclick = (e) => {
    const list = $("pbList");
    const hidden = list.classList.toggle("hide");
    e.currentTarget.textContent = hidden ? "显示列表" : "隐藏列表";
  };
  $("pbSelClear").onclick = () => {
    selected.clear();
    renderList();
  };
  $("pbSelDel").onclick = async () => {
    const ids = [...selected];
    if (!ids.length) return;
    const ok = await confirmDialog({
      title: "批量删除录像段",
      text: `将删除 ${ids.length} 段，文件立即从磁盘移除，无法恢复。`,
      danger: true,
      okText: "全部删除",
    });
    if (!ok) return;
    let deleted = 0, failed = 0;
    for (let i = 0; i < ids.length; i += 100) {
      try {
        const r = await api("/api/recordings/delete", { method: "POST", body: { ids: ids.slice(i, i + 100) } });
        deleted += r.deleted || 0;
        failed += r.failed || 0;
      } catch (e) {
        toast(e.message, "err");
        break;
      }
    }
    selected.clear();
    toast(`已删除 ${deleted} 段${failed ? `，${failed} 段失败` : ""}`, failed ? "warn" : "ok");
    loadDay();
  };
  $("pbDate").onchange = (e) => {
    day = e.target.value || dayKey(Date.now());
    renderDays();
    loadDay();
  };
  $("pbPrev").onclick = () => shiftDay(-1);
  $("pbNext").onclick = () => shiftDay(1);
  const headToday = $("pbHeadToday");
  if (headToday) headToday.onclick = () => {
    day = dayKey(Date.now());
    $("pbDate").value = day;
    renderDays();
    loadDay();
  };

  function shiftDay(delta) {
    const t = dayStart(day) + delta * 86400e3;
    day = dayKey(t);
    $("pbDate").value = day;
    renderDays();
    loadDay();
  }

  const onKey = (e) => {
    if (e.target.matches("input,select,textarea")) return;
    const v = dual.current;
    switch (e.key) {
      case " ": e.preventDefault(); $("pbPlay").click(); break;
      case "m":
      case "M": setMuted(!pbMuted); break;
      case "ArrowLeft": e.preventDefault(); seekBy(e.shiftKey ? -30 : -5); break;
      case "ArrowRight": e.preventDefault(); seekBy(e.shiftKey ? 30 : 5); break;
      case "[":
      case "]": {
        const i = SPEEDS.indexOf(speed);
        speed = SPEEDS[Math.max(0, Math.min(SPEEDS.length - 1, i + (e.key === "]" ? 1 : -1)))];
        $("pbSpeed").value = String(speed);
        dual.setRate(speed);
        toast(speed + "×", "", 900);
        break;
      }
      case "f": $("pbFs").click(); break;
      case ",": e.preventDefault(); stepFrame(-1); break;
      case ".": e.preventDefault(); stepFrame(1); break;
      case "n": case "N": e.preventDefault(); stepDetection(1); break;
      case "p": case "P": e.preventDefault(); stepDetection(-1); break;
    }
  };
  document.addEventListener("keydown", onKey);

  renderLenses();
  renderDays();
  await loadDay();
  if (!segments.length) $("pbEmpty").textContent = "这一天没有录像";

  return () => {
    document.removeEventListener("keydown", onKey);
    window.removeEventListener("resize", onResize);
    dual.stop();
    tl.destroy();
  };
}
