// views/events.js — event browser: filters, infinite scroll, batch actions, detail.

import { api, mediaURL, download } from "../api.js";
import { lensList, lensName } from "../store.js";
import { esc, fmtT, fmtHM, fmtWhen, fmtDayLabel, fmtAgo, labelOf, colorOf, fmtDur, dayKey } from "../util.js";
import { confirmDialog, modal, toast, empty, icon } from "../ui.js";
import { navigate } from "../router.js";

const PAGE = 60;
const TYPES = [
  { k: "", label: "全部" },
  { k: "person", label: "人" },
  { k: "vehicle", label: "车" },
  { k: "pet", label: "宠物" },
  { k: "motion", label: "移动" },
  { k: "line", label: "越线" },
  { k: "dwell", label: "停留" },
];

export function render(root, query = {}) {
  const lenses = lensList();
  const state = {
    type: query.type || "",
    lens: query.lens || "",
    handled: "",
    clip: "",
    q: "",
    person: 0,
    personName: "",
    total: 0,
    range: query.range || "7d",
    hour: null,
    bucket: 3600e3,
    offset: 0,
    items: [],
    more: true,
    loading: false,
    selected: new Set(),
  };

  // Detection can be switched off per lens (and per camera). When it is, that
  // lens silently produces no events at all, which reads as "the feature is
  // broken". Say it out loud instead of leaving an empty list unexplained.
  const offLenses = lenses.filter((l) => l.lens && l.lens.enabled !== false && l.lens.detect === false);
  const offNote = offLenses.length
    ? `<a class="banner warn" href="#/cameras" title="去相机页打开">
         ${icon("warn")}
         <span>${offLenses.length} 路镜头的检测已关闭：${esc(offLenses.slice(0, 3).map((l) => l.name).join("、"))}${offLenses.length > 3 ? " 等" : ""}。
         这些镜头不会产生新事件，去相机页把「检测」打开。</span>
       </a>`
    : "";

  root.innerHTML = `
    <div class="page-head">
      <div><h2>事件</h2><p class="sub">按类型、镜头和时间筛选；点卡片看切片与检测明细，勾选可批量处理。</p></div>
      <div class="page-actions">
        <span class="badge" id="evCount"></span>
        <span class="chip-btn" id="evLive" title="新事件会自己冒出来；断线时这里变灰，EventSource 会自动重连">连接中</span>
        <button class="btn sm subtle" id="evReload">${icon("refresh")}刷新</button>
      </div>
    </div>

    ${offNote}

    <div class="toolbar">
      <div class="chips" id="evTypes" role="group" aria-label="事件类型">
        ${TYPES.map((t) => `<button class="chip-btn ${t.k === state.type ? "on" : ""}" data-type="${t.k}">${t.label}</button>`).join("")}
      </div>
      <label class="toolbar-field"><span>时间</span>
        <select id="evRange">
          <option value="1d">今天</option>
          <option value="7d" selected>近 7 天</option>
          <option value="30d">近 30 天</option>
          <option value="all">全部</option>
        </select>
      </label>
      <details class="ev-more" id="evMore">
        <summary class="chip-btn" id="evMoreBtn">更多筛选<span class="ev-more-state" id="evMoreState"></span></summary>
        <div class="ev-more-body">
          <label class="toolbar-field grow"><span>搜索</span>
            <input id="evQ" type="search" placeholder="车 昨天 / 人名 / 规则名" autocomplete="off">
          </label>
          <button class="chip-btn" id="evClip" title="只看已经生成切片的事件">有切片</button>
          <span class="chip-btn hide" id="evPersonChip" title="点击取消">
            <span id="evPersonName"></span> ${icon("x")}
          </span>
          <label class="toolbar-field"><span>人物</span>
            <select id="evPerson"><option value="">全部人物</option></select>
          </label>
          <label class="toolbar-field"><span>镜头</span>
            <select id="evLens">
              <option value="">全部镜头</option>
              ${lenses.map((l) => `<option value="${esc(l.id)}" ${l.id === state.lens ? "selected" : ""}>${esc(l.name)}</option>`).join("")}
            </select>
          </label>
          <label class="toolbar-field"><span>状态</span>
            <select id="evHandled">
              <option value="">全部</option>
              <option value="0">未处理</option>
              <option value="1">已处理</option>
            </select>
          </label>
        </div>
      </details>
    </div>

    <div class="chips hide" id="evParsed" aria-live="polite"></div>

    <details class="ev-den-wrap" id="evDenWrap">
      <summary class="ev-den-sum">事件密度<span class="dim">按小时看今天什么时候最忙</span></summary>
      <div class="card ev-density" id="evDensity">
        <div class="ev-den-head">
          <span id="evDenTitle">事件密度</span>
          <span class="grow"></span>
          <button class="btn sm ghost hide" id="evDenClear">${icon("x")}清除小时筛选</button>
        </div>
        <canvas id="evDenCanvas" height="64" role="img" aria-label="事件密度"></canvas>
      </div>
    </details>

    <div class="row hide" id="evBatch">
      <span class="badge blue" id="evSelCount">已选 0</span>
      <button class="btn sm" id="evMark">${icon("check")}标记已处理</button>
      <button class="btn sm danger" id="evDel">${icon("trash")}删除</button>
      <button class="btn sm ghost" id="evClearSel">取消选择</button>
    </div>

    <div class="ev-grid" id="evGrid"></div>
    <div id="evSentinel" style="height:40px"></div>`;

  const $ = (id) => root.querySelector("#" + id);
  const grid = $("evGrid");

  function fromMS() {
    const now = Date.now();
    if (state.range === "1d") return new Date().setHours(0, 0, 0, 0);
    if (state.range === "7d") return now - 7 * 86400e3;
    if (state.range === "30d") return now - 30 * 86400e3;
    return 0;
  }

  // The density strip always covers a bounded window; "全部" uses the same 30
  // days as the list, otherwise the bar chart would be meaningless.
  function densityWindow() {
    // Buckets returned by /api/stats/series are aligned to the epoch (hour or
    // day), so the window has to be aligned too — otherwise every lookup misses
    // and the strip draws nothing.
    const bucket = state.range === "1d" || state.range === "7d" ? 3600e3 : 86400e3;
    const now = Date.now();
    const rawFrom = state.range === "1d" ? new Date().setHours(0, 0, 0, 0) : now - (state.range === "7d" ? 7 : 30) * 86400e3;
    const from = Math.floor(rawFrom / bucket) * bucket;
    const to = Math.ceil(now / bucket) * bucket;
    return { from, to, bucket };
  }

  function queryString(offset) {
    const q = new URLSearchParams({ limit: String(PAGE), offset: String(offset) });
    if (state.type) q.set("type", state.type);
    if (state.lens) q.set("lens", state.lens);
    if (state.handled) q.set("handled", state.handled);
    if (state.clip) q.set("clip", state.clip);
    if (state.q) q.set("q", state.q);
    if (state.person) q.set("person", String(state.person));
    if (state.hour != null) {
      q.set("from", String(state.hour));
      q.set("to", String(state.hour + state.bucket));
    } else {
      const from = fromMS();
      if (from) q.set("from", String(from));
    }
    return q.toString();
  }

  async function load(reset) {
    if (state.loading) return;
    state.loading = true;
    if (reset) { state.offset = 0; state.items = []; state.more = true; grid.innerHTML = skeleton(); }
    try {
      const d = await api("/api/events?" + queryString(state.offset));
      const list = d.events || [];
      state.items = state.items.concat(list);
      state.offset += list.length;
      state.more = list.length === PAGE;
      state.total = typeof d.total === "number" ? d.total : state.items.length;
      renderGrid();
      renderParsed(d.parsed);
      updateMoreState();
      $("evCount").textContent = state.total === state.items.length
        ? `${state.total} 条`
        : `${state.items.length} / ${state.total} 条`;
    } catch (e) {
      toast(e.message, "err");
      if (reset) grid.innerHTML = empty("加载失败");
    } finally {
      state.loading = false;
    }
  }

  // Show what the phrase was understood as, so a word that narrowed the list
  // is visible instead of mysterious.
  function renderParsed(p) {
    const box = $("evParsed");
    if (!box) return;
    const chips = (p && p.chips) || [];
    box.innerHTML = chips.map((c) => `<span class="chip-btn on">${esc(c)}</span>`).join("");
    box.classList.toggle("hide", chips.length === 0);
  }

  const skeleton = () => Array.from({ length: 8 }, () => `<div class="ev-card"><div class="skeleton" style="height:124px;border-radius:0"></div><div class="meta"><span class="skeleton" style="width:60%"></span></div></div>`).join("");

  // A busy doorway produces dozens of near-identical motion events. Collapse
  // runs of the same lens+type that follow each other within two minutes into a
  // single card that carries the repeat count, so the wall stays readable.
  const GROUP_GAP_MS = 120000;
  function group(items) {
    const out = [];
    for (const e of items) {
      const prev = out[out.length - 1];
      if (prev && prev.lens_id === e.lens_id && prev.type === e.type && Math.abs(prev.start_ms - e.start_ms) <= GROUP_GAP_MS) {
        prev._n = (prev._n || 1) + 1;
        prev._last = Math.min(prev._last || prev.start_ms, e.start_ms);
        if (e.score > (prev._score || 0)) prev._score = e.score;
        continue;
      }
      out.push({ ...e, _n: 1, _last: e.start_ms, _score: e.score });
    }
    return out;
  }

  // faceButtons renders the recognised names inline with the event type. The
  // name is the answer the operator actually wants ("who was that"), so it sits
  // on the same line as the type instead of a row of its own.
  function faceButtons(e) {
    const seen = new Set();
    const out = [];
    for (const f of e.faces || []) {
      if (!f.name || !f.person_id || seen.has(f.person_id)) continue;
      seen.add(f.person_id);
      out.push(`<button class="ev-face-btn" data-person="${f.person_id}" data-name="${esc(f.name)}" title="只看这个人的事件">${esc(f.name)}</button>`);
    }
    return out.length ? ` · ${out.join("、")}` : "";
  }

  // The event card has to say why it has no name, otherwise "recognition is bad"
  // is all the operator can ever conclude. The server writes one verdict per
  // event; this turns it into four words.
  const WHY = {
    no_person: "\u6ca1\u6709\u8eab\u4f53",
    too_small: "\u592a\u5c0f",
    too_dark: "\u592a\u6697",
    low_quality: "\u592a\u7cca",
    low_score: "\u4e0d\u50cf\u8138",
    side_face: "\u4fa7\u8138",
  };
  const VERDICT = {
    unknown: "\u6ca1\u8ba4\u51fa\u6765",
    small: "\u592a\u5c0f",
    night: "\u591c\u95f4",
    no_face: "\u6ca1\u68c0\u51fa",
    cooldown: "\u51b7\u5374\u4e2d",
  };

  function faceWhy(e) {
    const st = e.face_status || "";
    if (!st || st === "named") return "";
    let text = VERDICT[st] || st;
    if (st.startsWith("rejected:")) {
      const why = st.slice(9);
      text = WHY[why] || why;
    }
    return `<span class="ev-why" title="\u4eba\u8138\u8bc6\u522b\uff1a${esc(text)}">\u4eba\u8138 ${esc(text)}</span>`;
  }

  function card(e) {
    const sel = state.selected.has(e.id);
    const names = [...new Set((e.faces || []).filter((f) => f.name).map((f) => f.name))];
    // A grouped card covers a run, and the list is newest-first, so the row's own
    // start_ms is the *end* of the run. Sort the two before printing or a merged
    // card reads "07:41 – 07:40".
    const lo = e._n > 1 ? Math.min(e.start_ms, e._last) : e.start_ms;
    const hi = e._n > 1 ? Math.max(e.start_ms, e._last) : 0;
    const when = hi ? `${esc(fmtWhen(lo))} – ${esc(fmtHM(hi))}` : esc(fmtWhen(lo));
    return `<div class="ev-card ${e.handled ? "" : "unread"} ${sel ? "sel" : ""}" data-id="${e.id}"
        style="--type-color:${colorOf(e.type)}">
      <input type="checkbox" class="pick" data-pick="${e.id}" ${sel ? "checked" : ""} aria-label="选择事件">
      <div class="ev-shot"><img loading="lazy" decoding="async" src="${mediaURL(`/api/events/${e.id}/thumb?w=480`)}" srcset="${mediaURL(`/api/events/${e.id}/thumb?w=480`)} 480w, ${mediaURL(`/api/events/${e.id}/thumb`)} 960w" sizes="(max-width: 720px) 45vw, 232px" alt=""
        onerror="this.parentNode.classList.add('missing')"><span class="ev-shot-ph">无快照</span></div>
      <div class="meta">
        <span class="ev-type"><i style="background:${colorOf(e.type)}"></i><b>${esc(labelOf(e.type))}</b> · ${esc(lensName(e.lens_id))}${e._n > 1 ? ` <span class="badge">×${e._n}</span>` : ""}${faceButtons(e)}${faceWhy(e)}</span>
        <span title="${esc(fmtT(e.start_ms))}">${when}</span>
      </div>
      <div class="ev-sub">
        <span>${e.score ? "分数 " + e.score.toFixed(2) : "无分数"}</span>
        <span>${e.clip_path ? "有切片" : "仅快照"}${e.handled ? " · 已处理" : ""}</span>
      </div>
      ${ruleName(e) ? `<div class="ev-rule">${icon("filter")}<span>${esc(ruleName(e))}</span></div>` : ""}
    </div>`;
  }

  // Always renders the whole list from state.items. Re-rendering everything is
  // the only way group() can merge a run that straddles a page boundary, and
  // it also guarantees the skeleton placeholders are replaced on the first page
  // instead of being appended to.
  function renderGrid() {
    // A 30 day range otherwise reads as one continuous scroll of "08:15",
    // so stamp a separator the moment the calendar day changes.
    const now = Date.now();
    let day = null;
    const html = [];
    for (const e of group(state.items)) {
      const key = dayKey(e._last || e.start_ms);
      if (key !== day) {
        day = key;
        html.push(`<div class="ev-day"><span>${esc(fmtDayLabel(e.start_ms, now))}</span></div>`);
      }
      html.push(card(e));
    }
    grid.innerHTML = html.join("") || empty("没有匹配的事件");
    bindCards();
    updateBatchBar();
  }

  function bindCards() {
    grid.querySelectorAll(".ev-card").forEach((n) => {
      n.onclick = (ev) => {
        if (ev.target.matches("[data-pick]")) return;
        openDetail(Number(n.dataset.id));
      };
      const pick = n.querySelector("[data-pick]");
      if (pick) pick.onchange = () => {
        const id = Number(pick.dataset.pick);
        if (pick.checked) state.selected.add(id); else state.selected.delete(id);
        n.classList.toggle("sel", pick.checked);
        updateBatchBar();
      };
    });
    // A recognised face is the strongest filter there is ("show me everyone
    // called 奶奶"), so the badge on the card doubles as the entry point.
    grid.querySelectorAll(".ev-face-btn").forEach((b) => {
      b.onclick = (ev) => {
        ev.stopPropagation();
        setPerson(Number(b.dataset.person), b.dataset.name || "");
      };
    });
  }

  // loadPersons fills the dropdown with the people who actually have a stored
  // face; an empty library leaves just "全部人物" rather than a list of names
  // that can never match.
  async function loadPersons() {
    const sel = $("evPerson");
    if (!sel) return;
    try {
      const res = await api("/api/persons");
      const rows = (res.persons || []).filter((p) => (p.face_count || 0) > 0);
      sel.insertAdjacentHTML("beforeend", rows
        .map((p) => `<option value="${p.id}">${esc(p.name)}</option>`)
        .join(""));
      sel.value = String(state.person || "");
    } catch {
      // Clicking a name on a card still filters, so a failed fetch is not fatal.
    }
  }

  function setPerson(id, name) {
    state.person = id || 0;
    state.personName = name || "";
    const sel = $("evPerson");
    if (sel) sel.value = String(state.person || "");
    const chip = $("evPersonChip");
    chip.classList.toggle("hide", !state.person);
    $("evPersonName").textContent = state.personName;
    load(true);
  }

  function updateBatchBar() {
    const n = state.selected.size;
    $("evBatch").classList.toggle("hide", n === 0);
    $("evSelCount").textContent = `已选 ${n}`;
  }

  async function openDetail(id) {
    const m = modal({ title: "事件", html: `<div class="spin-row">加载中…</div>`, wide: true });
    try {
      const e = await api("/api/events/" + id);
      const dets = safeParse(e.detections);
      const dur = Math.max(1, e.end_ms - e.start_ms);
      const who = [...new Set((e.faces || []).filter((f) => f.name).map((f) => f.name))];
      if (who.length) m.setTitle(`${who.join("、")} 出现在 ${lensName(e.lens_id)}`);
      const media = e.clip_path
        ? `<video id="evClip" controls autoplay playsinline src="${mediaURL(`/api/events/${id}/clip`)}"></video>`
        : `<div class="ev-shot big"><img src="${mediaURL(`/api/events/${id}/thumb`)}" alt="事件快照"
            onerror="this.parentNode.classList.add('missing')"><span class="ev-shot-ph">这次没有留下快照</span></div><div class="hint">切片在录像段结束后自动生成。</div>`;
      m.body.innerHTML = `
        <div class="ev-detail">
          <div class="ev-media">${media}</div>
          <div class="ev-info">
            <div class="chips">
              <span class="badge" style="color:${colorOf(e.type)};border-color:${colorOf(e.type)}55">${esc(labelOf(e.type))}</span>
              <span class="badge">${esc(lensName(e.lens_id))}</span>
              ${who.length
                ? `<span class="badge ok">${icon("user")}${esc(who.join("、"))}</span>`
                : (e.has_person ? '<span class="badge warn">有人</span>' : "")}
              <span class="badge ${e.handled ? "ok" : ""}">${e.handled ? "已处理" : "未处理"}</span>
            </div>
            <dl class="kv">
              <dt>时间</dt><dd>${fmtT(e.start_ms)}</dd>
              <dt>持续</dt><dd class="num">${fmtDur(dur)}</dd>
              <dt>分数</dt><dd class="num">${e.score ? e.score.toFixed(2) : "—"}</dd>
              <dt>切片</dt><dd>${e.clip_path ? "已生成" : "尚未生成"}</dd>
            </dl>
            ${(e.faces || []).length ? `<div><div class="section-title">识别到的人</div><div class="chips">${
              (e.faces || []).map((f) => f.name
                ? `<span class="badge ok">${icon("user")}${esc(f.name)} <span class="num">${(f.score || 0).toFixed(2)}</span></span>`
                : `<span class="badge">陌生人 <span class="num">${(f.score || 0).toFixed(2)}</span></span>`).join("")}</div></div>` : ""}
            ${dets.length ? `<div class="table-wrap"><table class="tbl tight">
              <thead><tr><th>类别</th><th class="num">分数</th><th>位置</th></tr></thead><tbody>
              ${dets.map((d) => `<tr><td>${esc(labelOf(d.label) + " " + d.label)}</td><td class="num">${(d.score || 0).toFixed(2)}</td>
              <td class="mono">x${(d.box.x * 100).toFixed(0)}% y${(d.box.y * 100).toFixed(0)}% w${(d.box.w * 100).toFixed(0)}% h${(d.box.h * 100).toFixed(0)}%</td></tr>`).join("")}
              </tbody></table></div>` : `<div class="hint">这条事件没有检测明细。</div>`}
          </div>
        </div>`;

      m.foot.innerHTML = `
        <button class="btn" data-act="handled">${e.handled ? "标记未处理" : "标记已处理"}</button>
        <button class="btn" data-act="jump">跳转回放</button>
        ${e.clip_path ? `<button class="btn" data-act="dl">下载切片</button>` : ""}
        <button class="btn danger" data-act="del">删除</button>`;
      m.foot.querySelector('[data-act="handled"]').onclick = async () => {
        try {
          await api(`/api/events/${id}/handled`, { method: "POST", body: { handled: !e.handled } });
          m.close();
          load(true);
        } catch (err) { toast(err.message, "err"); }
      };
      m.foot.querySelector('[data-act="jump"]').onclick = () => {
        m.close();
        // dayKey gives a zero-padded YYYY-MM-DD; fmtT is locale text and would
        // yield "2026-12-1 " which the playback date input rejects.
        navigate("/playback", { lens: e.lens_id, day: dayKey(e.start_ms), t: String(e.start_ms - 5000) });
      };
      const dl = m.foot.querySelector('[data-act="dl"]');
      if (dl) dl.onclick = () => download(`/api/events/${id}/clip`, `kanjia-event-${id}.mp4`).catch((err) => toast(err.message, "err"));
      m.foot.querySelector('[data-act="del"]').onclick = async () => {
        const ok = await confirmDialog({ title: "删除事件", text: "将同时删除缩略图与切片。", danger: true, okText: "删除" });
        if (!ok) return;
        try {
          await api("/api/events/" + id, { method: "DELETE" });
          m.close();
          load(true);
        } catch (err) { toast(err.message, "err"); }
      };
    } catch (e) {
      m.body.innerHTML = `<div class="msg err">${esc(e.message)}</div>`;
    }
  }

  function safeParse(s) {
    if (!s) return [];
    try { const v = JSON.parse(s); return Array.isArray(v) ? v : []; } catch { return []; }
  }

  // Region-rule events carry {"rule":"门口","track_id":4} in zones. Showing the
  // rule name on the card is what makes a "停留" card actionable: without it the
  // operator has to open the detail to learn which area fired.
  function ruleName(e) {
    if (!e.zones) return "";
    try {
      const z = JSON.parse(e.zones);
      return (z && typeof z.rule === "string" && z.rule) || "";
    } catch { return ""; }
  }

  // --- density strip -------------------------------------------------------
  // A day of "someone walked past" events is unreadable as a list of cards, but
  // the shape of the day is obvious as a histogram. Clicking a bar filters the
  // list to that hour/day.
  let density = { from: 0, to: 0, bucket: 3600e3, bars: [] };

  async function drawDensity() {
    const { from, to, bucket } = densityWindow();
    const q = new URLSearchParams({ from: String(from), to: String(to), bucket: bucket === 3600e3 ? "hour" : "day" });
    if (state.lens) q.set("lens", state.lens);
    try {
      const d = await api("/api/stats/series?" + q.toString());
      const byBucket = new Map();
      for (const p of d.points || []) {
        const b = byBucket.get(p.bucket_ms) || {};
        b[p.type] = (b[p.type] || 0) + p.count;
        byBucket.set(p.bucket_ms, b);
      }
      const bars = [];
      for (let t = from; t < to; t += bucket) bars.push({ at: t, types: byBucket.get(t) || {} });
      density = { from, to, bucket, bars, base: state.range === "1d" || state.range === "7d"
        ? `事件密度 · 按小时（${state.range === "1d" ? "今天" : "近 7 天"}）`
        : "事件密度 · 按天（近 30 天）" };
      updateDenTitle();
      paintDensity();
    } catch {
      /* the strip is a nicety: a failed fetch must not break the list */
    }
  }

  function updateDenTitle() {
    const t = $("evDenTitle");
    if (!t) return;
    t.textContent = state.hour == null
      ? (density.base || "事件密度")
      : `已筛选 ${fmtHM(state.hour)} – ${fmtHM(state.hour + state.bucket)}（点同一根柱取消）`;
  }

  function paintDensity() {
    const cv = $("evDenCanvas");
    if (!cv) return;
    const dpr = window.devicePixelRatio || 1;
    const w = cv.clientWidth || 600;
    const h = 64;
    cv.width = Math.round(w * dpr);
    cv.height = Math.round(h * dpr);
    const g = cv.getContext("2d");
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    const { bars, bucket } = density;
    if (!bars.length) return;
    const bw = w / bars.length;
    let max = 0;
    for (const b of bars) max = Math.max(max, Object.values(b.types).reduce((s, n) => s + n, 0));
    max = Math.max(1, max);
    bars.forEach((b, i) => {
      const x = i * bw;
      const total = Object.values(b.types).reduce((s, n) => s + n, 0);
      let y = h - 2;
      for (const [type, n] of Object.entries(b.types)) {
        const hh = Math.max(1, (n / max) * (h - 8));
        g.fillStyle = colorOf(type);
        g.fillRect(x + 1, y - hh, Math.max(1, bw - 2), hh);
        y -= hh;
      }
      if (!total) {
        g.fillStyle = "#232c39";
        g.fillRect(x + 1, h - 3, Math.max(1, bw - 2), 1);
      }
      if (state.hour != null && state.hour === b.at) {
        g.strokeStyle = "#e7edf5";
        g.lineWidth = 1;
        g.strokeRect(x + 0.5, 0.5, Math.max(1, bw - 1), h - 1);
      }
    });
    cv.title = `${bars.length} 个区间 · 最高 ${max} 条`;
    cv.dataset.bucket = String(bucket);
  }

  $("evDenCanvas").addEventListener("click", (e) => {
    const cv = e.currentTarget;
    const rect = cv.getBoundingClientRect();
    const { bars, bucket } = density;
    if (!bars.length) return;
    const i = Math.floor(((e.clientX - rect.left) / rect.width) * bars.length);
    const b = bars[Math.max(0, Math.min(bars.length - 1, i))];
    if (!b) return;
    if (state.hour === b.at) {
      state.hour = null;
    } else {
      state.hour = b.at;
      state.bucket = bucket;
    }
    $("evDenClear").classList.toggle("hide", state.hour == null);
    updateDenTitle();
    paintDensity();
    load(true);
  });
  $("evDenClear").onclick = () => {
    state.hour = null;
    $("evDenClear").classList.add("hide");
    updateDenTitle();
    paintDensity();
    load(true);
  };
  window.addEventListener("resize", () => paintDensity());

  $("evTypes").onclick = (e) => {
    const b = e.target.closest("[data-type]");
    if (!b) return;
    state.type = b.dataset.type;
    root.querySelectorAll("#evTypes .chip-btn").forEach((x) => x.classList.toggle("on", x === b));
    load(true);
  };
  $("evLens").onchange = (e) => { state.lens = e.target.value; drawDensity(); load(true); };
  $("evHandled").onchange = (e) => { state.handled = e.target.value; load(true); };
  $("evClip").onclick = () => {
    state.clip = state.clip ? "" : "1";
    $("evClip").classList.toggle("on", !!state.clip);
    load(true);
  };
  $("evPersonChip").onclick = () => setPerson(0, "");
  $("evPerson").onchange = (e) => {
    const sel = e.target;
    setPerson(Number(sel.value) || 0, sel.selectedOptions[0]?.textContent || "");
  };
  loadPersons();
  // Typing fires on every keystroke; wait for a pause so the server sees one
  // query instead of one per character.
  let qTimer = null;
  $("evQ").oninput = (e) => {
    const v = e.target.value.trim();
    clearTimeout(qTimer);
    qTimer = setTimeout(() => {
      if (v === state.q) return;
      state.q = v;
      load(true);
    }, 300);
  };
  $("evRange").onchange = (e) => { state.range = e.target.value; state.hour = null; $("evDenClear").classList.add("hide"); drawDensity(); load(true); };

  // A phone cannot afford a filter wall above the list: the common controls
  // (type + range) stay on the first screen, the rest lives behind one
  // disclosure whose label says how many conditions are active. On a desktop
  // both are open by default, so nothing moved for a mouse user.
  if (window.matchMedia("(min-width:721px)").matches) {
    $("evMore").open = true;
    $("evDenWrap").open = true;
  }
  function updateMoreState() {
    const n = [state.q, state.lens, state.handled, state.clip, state.person ? "1" : ""].filter(Boolean).length;
    const el = $("evMoreState");
    if (el) el.textContent = n ? ` · ${n} 项已设` : "";
  }
  $("evMore").addEventListener("toggle", updateMoreState);
  updateMoreState();
  $("evReload").onclick = () => { drawDensity(); load(true); };
  $("evClearSel").onclick = () => {
    state.selected.clear();
    grid.querySelectorAll(".ev-card").forEach((n) => { n.classList.remove("sel"); const p = n.querySelector("[data-pick]"); if (p) p.checked = false; });
    updateBatchBar();
  };
  $("evMark").onclick = async () => {
    for (const id of state.selected) {
      try { await api(`/api/events/${id}/handled`, { method: "POST", body: { handled: true } }); } catch {}
    }
    toast(`已处理 ${state.selected.size} 条`, "ok");
    state.selected.clear();
    load(true);
  };
  $("evDel").onclick = async () => {
    const ok = await confirmDialog({ title: "删除事件", text: `将删除选中的 ${state.selected.size} 条事件及其文件。`, danger: true, okText: "删除" });
    if (!ok) return;
    for (const id of state.selected) {
      try { await api("/api/events/" + id, { method: "DELETE" }); } catch {}
    }
    toast(`已删除 ${state.selected.size} 条`, "ok");
    state.selected.clear();
    load(true);
  };

  const io = new IntersectionObserver((entries) => {
    if (entries.some((x) => x.isIntersecting) && state.more && !state.loading) load(false);
  }, { rootMargin: "300px" });
  io.observe($("evSentinel"));

  // Live updates. The server pushes every new event over SSE, so a doorway that
  // catches someone shows up without the operator pressing 刷新. The stream is
  // an optimisation, not a dependency: if it errors, EventSource retries on its
  // own and the manual button still works, which is why the chip only reports
  // the connection state instead of hiding the list.
  let es = null;
  const liveChip = $("evLive");
  const setLive = (on) => { if (liveChip) { liveChip.classList.toggle("on", on); liveChip.textContent = on ? "实时" : "离线"; } };
  function acceptLive(e) {
    if (state.type && e.type !== state.type) return false;
    if (state.lens && e.lens_id !== state.lens) return false;
    if (state.handled === "0" && e.handled) return false;
    if (state.handled === "1" && !e.handled) return false;
    if (state.clip && !e.clip_path) return false;
    // A text query or a person filter is a server-side judgement; guessing here
    // would show a card that the filter says should be hidden.
    if (state.q.trim() || state.person) return false;
    const now = Date.now();
    const span = state.range === "1d" ? 86400e3 : state.range === "7d" ? 7 * 86400e3 : state.range === "30d" ? 30 * 86400e3 : 0;
    if (span && now - (e.start_ms || 0) > span) return false;
    return true;
  }
  function connectLive() {
    const t = localStorage.getItem("kanjia_token") || "";
    if (!t) return;
    try {
      es = new EventSource("/api/events/stream?t=" + encodeURIComponent(t));
    } catch (e) {
      setLive(false);
      return;
    }
    es.onopen = () => setLive(true);
    es.onerror = () => setLive(false);
    es.addEventListener("event", (ev) => {
      let note = null;
      try { note = JSON.parse(ev.data); } catch (e) { return; }
      const e = note && note.event;
      if (!e || !e.id || !acceptLive(e)) return;
      if (state.items.some((x) => x.id === e.id)) return;
      state.items.unshift(e);
      state.total += 1;
      renderGrid();
      $("evCount").textContent = state.total === state.items.length
        ? `${state.total} 条`
        : `${state.items.length} / ${state.total} 条`;
    });
  }

  drawDensity();
  load(true);
  connectLive();
  if (query.id) setTimeout(() => openDetail(Number(query.id)), 120);

  return () => { io.disconnect(); if (es) { es.close(); es = null; } };
}
