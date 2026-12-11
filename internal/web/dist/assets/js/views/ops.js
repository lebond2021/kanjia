// views/ops.js — operations: the audit trail and the disks recordings live on.
//
// Both halves answer questions an operator only asks when something is wrong
// ("who deleted that camera", "is this disk about to die"), so they live
// together instead of being scattered across the settings page.

import { api } from "../api.js";
import { icon, empty } from "../ui.js";
import { esc, fmtT, fmtB, fmtAgo, startOfDay } from "../util.js";

const TABS = [
  { k: "audit", label: "审计日志" },
  { k: "media", label: "媒体状态" },
  { k: "disks", label: "磁盘健康" },
];

const RANGES = [
  { k: "", label: "全部时间" },
  { k: "1d", label: "今天" },
  { k: "7d", label: "近 7 天" },
  { k: "30d", label: "近 30 天" },
];

const HEALTH = {
  passed: { cls: "ok", text: "正常" },
  failing: { cls: "err", text: "即将故障" },
  unknown: { cls: "", text: "未知" },
};

export function render(root, query = {}) {
  const state = {
    tab: query.tab === "disks" ? "disks" : query.tab === "media" ? "media" : "audit",
    actor: "",
    action: "",
    q: "",
    range: "",
    entries: [],
    cursor: 0,
    done: false,
    loading: false,
    facets: { actions: [], actors: [] },
    facetsLoaded: false,
    forbidden: false,
    disks: [],
    smartctl: null,
    disksError: "",
  };

  root.innerHTML = `
    <div class="page-head">
      <div>
        <h2>运维</h2>
        <p class="sub">谁改过什么，以及录像所在的磁盘还能撑多久。</p>
      </div>
      <div class="page-actions">
        <div class="seg" id="opsTabs">
          ${TABS.map((t) => `<button data-tab="${t.k}" class="${t.k === state.tab ? "on" : ""}">${esc(t.label)}</button>`).join("")}
        </div>
        <button class="btn sm subtle" id="opsReload">${icon("refresh")}刷新</button>
      </div>
    </div>
    <div id="opsBody"></div>`;

  const body = root.querySelector("#opsBody");

  root.querySelector("#opsTabs").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-tab]");
    if (!btn || btn.dataset.tab === state.tab) return;
    state.tab = btn.dataset.tab;
    root.querySelectorAll("#opsTabs button").forEach((b) => b.classList.toggle("on", b.dataset.tab === state.tab));
    // Keep the tab in the URL without a full re-dispatch: switching tabs should
    // not tear down the page or scroll to the top.
    history.replaceState(null, "", "#/ops?tab=" + state.tab);
    draw();
  });

  root.querySelector("#opsReload").onclick = () => {
    if (state.tab === "audit") {
      state.facetsLoaded = false;
      state.entries = [];
      state.cursor = 0;
      state.done = false;
      loadAudit(true);
    } else if (state.tab === "media") {
      loadMedia();
    } else {
      loadDisks();
    }
  };

  function draw() {
    if (state.tab === "audit") drawAudit();
    else if (state.tab === "media") drawMedia();
    else drawDisks();
  }

  // ---------------------------------------------------------------- audit

  function sinceMS() {
    if (state.range === "1d") return startOfDay(Date.now());
    if (state.range === "7d") return Date.now() - 7 * 86400e3;
    if (state.range === "30d") return Date.now() - 30 * 86400e3;
    return 0;
  }

  function drawAudit() {
    body.innerHTML = `
      <div class="card">
        <div class="toolbar">
          <label class="toolbar-field"><span>操作者</span>
            <select id="opsActor"><option value="">全部</option></select>
          </label>
          <label class="toolbar-field"><span>动作</span>
            <select id="opsAction"><option value="">全部</option></select>
          </label>
          <label class="toolbar-field"><span>时间</span>
            <select id="opsRange">
              ${RANGES.map((r) => `<option value="${r.k}" ${r.k === state.range ? "selected" : ""}>${esc(r.label)}</option>`).join("")}
            </select>
          </label>
          <label class="toolbar-field grow"><span>关键词</span>
            <input id="opsQuery" type="search" placeholder="动作或详情里包含…" value="${esc(state.q)}">
          </label>
        </div>
        <div id="opsAuditList"><div class="spin-row"><div class="spinner"></div>加载中…</div></div>
      </div>`;

    const actorSel = body.querySelector("#opsActor");
    const actionSel = body.querySelector("#opsAction");
    const rangeSel = body.querySelector("#opsRange");
    const qInput = body.querySelector("#opsQuery");

    actorSel.onchange = () => { state.actor = actorSel.value; reload(); };
    actionSel.onchange = () => { state.action = actionSel.value; reload(); };
    rangeSel.onchange = () => { state.range = rangeSel.value; reload(); };
    let t = 0;
    qInput.oninput = () => {
      clearTimeout(t);
      t = setTimeout(() => { state.q = qInput.value.trim(); reload(); }, 250);
    };

    fillFacets();
    if (state.entries.length) drawEntries();
    else loadAudit(true);
  }

  function reload() {
    state.entries = [];
    state.cursor = 0;
    state.done = false;
    loadAudit(true);
  }

  async function fillFacets() {
    if (state.facetsLoaded) return;
    state.facetsLoaded = true;
    try {
      const d = await api("/api/audit/facets");
      state.facets = { actions: d.actions || [], actors: d.actors || [] };
    } catch (e) {
      if (e.status === 403) {
        state.forbidden = true;
        const list = body.querySelector("#opsAuditList");
        if (list) list.innerHTML = empty("审计日志只有管理员能看。");
        return;
      }
      return;
    }
    const actorSel = body.querySelector("#opsActor");
    const actionSel = body.querySelector("#opsAction");
    if (actorSel) {
      actorSel.innerHTML =
        `<option value="">全部</option>` +
        state.facets.actors.map((a) => `<option value="${esc(a)}" ${a === state.actor ? "selected" : ""}>${esc(a)}</option>`).join("");
    }
    if (actionSel) {
      actionSel.innerHTML =
        `<option value="">全部</option>` +
        state.facets.actions
          .map((a) => `<option value="${esc(a.action)}" ${a.action === state.action ? "selected" : ""}>${esc(a.action)} (${a.count})</option>`)
          .join("");
    }
  }

  async function loadAudit(reset) {
    if (state.loading || state.forbidden) return;
    state.loading = true;
    const qs = new URLSearchParams({ limit: "100" });
    if (state.actor) qs.set("actor", state.actor);
    if (state.action) qs.set("action", state.action);
    if (state.q) qs.set("q", state.q);
    const since = sinceMS();
    if (since) qs.set("since", String(since));
    if (!reset && state.cursor) qs.set("before", String(state.cursor));

    try {
      const d = await api("/api/audit?" + qs.toString());
      const rows = d.entries || [];
      state.entries = reset ? rows : state.entries.concat(rows);
      state.cursor = d.next_before || 0;
      state.done = !d.next_before;
    } catch (e) {
      state.loading = false;
      const list = body.querySelector("#opsAuditList");
      if (list) list.innerHTML = `<div class="msg err">${esc(e.message)}</div>`;
      return;
    }
    state.loading = false;
    drawEntries();
  }

  function drawEntries() {
    const list = body.querySelector("#opsAuditList");
    if (!list) return;
    if (!state.entries.length) {
      list.innerHTML = empty("这段时间没有操作记录。");
      return;
    }
    list.innerHTML = `
      <div class="table-wrap scroll">
        <table class="tbl tight">
          <thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>详情</th><th>来源</th></tr></thead>
          <tbody>
            ${state.entries
              .map(
                (e) => `<tr>
                  <td class="mono dim" title="${esc(fmtT(e.ts_ms))}">${esc(fmtAgo(e.ts_ms))}</td>
                  <td>${esc(e.actor)}</td>
                  <td class="mono">${esc(e.action)}</td>
                  <td class="dim">${esc(e.detail || "—")}</td>
                  <td class="mono dim">${esc(e.ip || "—")}</td>
                </tr>`,
              )
              .join("")}
          </tbody>
        </table>
      </div>
      <div style="margin-top:10px;display:flex;gap:8px;align-items:center">
        ${state.done ? '<span class="dim">已经到最早一条了。</span>' : `<button class="btn sm subtle" id="opsMore">加载更多</button>`}
      </div>`;

    const more = list.querySelector("#opsMore");
    if (more) more.onclick = () => { more.disabled = true; loadAudit(false); };
  }

  // ---------------------------------------------------------------- media

  // The per-lens media report already existed at /api/cameras/health but had no
  // page of its own: the overview only showed a summary. This tab is where an
  // operator answers "is this lens actually writing right now, and if not, why".
  const fmtAge = (ms, now) => {
    if (!ms) return "—";
    const d = Math.max(0, now - ms);
    if (d < 1000) return "刚刚";
    if (d < 60000) return Math.round(d / 1000) + " 秒前";
    if (d < 3600e3) return Math.round(d / 60000) + " 分钟前";
    return Math.round(d / 3600e3) + " 小时前";
  };

  function drawMedia() {
    body.innerHTML = `
      <div class="card">
        <div class="card-head"><h3>每镜头媒体状态</h3><span class="sub right">写入、关键帧、观看者与掉线</span></div>
        <div class="card-body">
          <p class="field-help">「写入」看的是录像进程最后一次真正把画面写进分段的时间，索引落后一个分段时它仍然准确；「关键帧」是最近一个 IDR 距今多久，超过几秒就说明上游在掉帧或卡住。</p>
          <div id="opsMediaList"><div class="spin-row"><div class="spinner"></div>读取中…</div></div>
        </div>
      </div>`;
    loadMedia();
  }

  async function loadMedia() {
    const list = body.querySelector("#opsMediaList");
    if (!list) return;
    let d;
    try {
      d = await api("/api/cameras/health");
    } catch (e) {
      list.innerHTML = `<div class="msg err">${esc(e.message)}</div>`;
      return;
    }
    const rep = (d && d.report) || {};
    const now = rep.at_ms || Date.now();
    const cams = rep.cameras || [];
    if (!cams.length) {
      list.innerHTML = empty("还没有配置相机。");
      return;
    }
    const rows = [];
    for (const c of cams) {
      const camBadges = [
        c.online ? `<span class="badge dot ok">在线</span>` : `<span class="badge dot err">离线</span>`,
        c.stalled ? `<span class="badge dot warn">上游卡住</span>` : "",
        c.reconnects ? `<span class="dim" style="font-size:11px">重连 ${c.reconnects}</span>` : "",
      ].join(" ");
      const lenses = c.lenses || [];
      if (!lenses.length) {
        rows.push(`<tr><td>${esc(c.name || c.id)}<div class="dim mono" style="font-size:11px">${esc(c.id)}</div></td>
          <td colspan="7" class="dim">这个相机没有可用镜头</td><td>${camBadges}</td></tr>`);
        continue;
      }
      lenses.forEach((l, i) => {
        const fresh = l.last_write_ms && now - l.last_write_ms < 90000;
        const recState = !l.recording
          ? `<span class="badge">不录像</span>`
          : fresh
            ? `<span class="badge dot ok">录像中</span>`
            : l.waiting_keyframe
              ? `<span class="badge dot warn">等待关键帧</span>`
              : `<span class="badge dot err">未写入</span>`;
        const view = c.viewers
          ? `${c.viewers}${c.viewers_stalled ? ` <span class="badge dot warn">${c.viewers_stalled} 卡住</span>` : ""}`
          : "—";
        rows.push(`<tr>
          <td>${i === 0 ? esc(c.name || c.id) : ""}${i === 0 ? `<div class="dim mono" style="font-size:11px">${esc(c.id)}</div>` : ""}
              <div class="dim" style="font-size:11px">${esc((l.lens || "").split("#")[1] ? "镜头 " + (l.lens || "").split("#")[1] : "")}</div></td>
          <td>${recState}${l.mode ? `<div class="dim" style="font-size:11px">${esc(l.mode)}</div>` : ""}</td>
          <td class="mono">${esc(fmtAge(l.last_write_ms, now))}</td>
          <td class="mono">${i === 0 && c.keyframe_age_ms >= 0 ? Math.round(c.keyframe_age_ms / 1000) + " s" : ""}</td>
          <td class="num mono">${l.segments || 0}</td>
          <td class="num mono">${l.dropped || 0}${l.segment_errors ? ` <span class="badge dot err">${l.segment_errors}</span>` : ""}</td>
          <td class="num mono">${i === 0 ? view : ""}</td>
          <td class="mono">${i === 0 ? (c.outage_ms > 0 ? Math.round(c.outage_ms / 1000) + " s" : c.down_ms > 0 ? Math.round(c.down_ms / 1000) + " s" : "—") : ""}</td>
          <td>${i === 0 ? camBadges : ""}</td>
        </tr>`);
      });
    }
    list.innerHTML = `<div class="table-wrap"><table class="tbl tight">
      <thead><tr><th>相机 / 镜头</th><th>状态</th><th>最近写入</th><th>关键帧</th><th class="num">段</th><th class="num">丢帧</th><th class="num">观看者</th><th>最近掉线</th><th>上游</th></tr></thead>
      <tbody>${rows.join("")}</tbody></table></div>`;
  }

  // ---------------------------------------------------------------- disks

  function drawDisks() {
    body.innerHTML = `
      <div class="card">
        <div id="opsDiskNote"></div>
        <div id="opsDiskList"><div class="spin-row"><div class="spinner"></div>读取磁盘…</div></div>
      </div>`;
    loadDisks();
  }

  async function loadDisks() {
    const list = body.querySelector("#opsDiskList");
    if (!list) return;
    try {
      const d = await api("/api/system/disks");
      state.disks = d.disks || [];
      state.smartctl = d.smartctl;
      state.disksError = "";
    } catch (e) {
      state.disksError = e.message;
    }
    drawDiskList();
  }

  function drawDiskList() {
    const list = body.querySelector("#opsDiskList");
    const note = body.querySelector("#opsDiskNote");
    if (!list || !note) return;
    if (state.disksError) {
      list.innerHTML = `<div class="msg err">${esc(state.disksError)}</div>`;
      return;
    }
    // Without smartctl the page can still say which disks exist and how big
    // they are; only the health column is missing. Say that once, at the top,
    // instead of repeating "unknown" on every row.
    note.innerHTML = state.smartctl === false
      ? `<div class="msg warn">这个容器里没有 <code>smartctl</code>：容量、型号和序列号仍然准，温度和健康度读不到。装一份 smartctl，或把宿主机的二进制挂进容器，这一列就会出现。</div>`
      : "";
    if (!state.disks.length) {
      list.innerHTML = empty("没找到物理磁盘（可能全都挂在虚拟设备上）。");
      return;
    }
    list.innerHTML = `
      <div class="table-wrap">
        <table class="tbl tight">
          <thead><tr><th>设备</th><th>型号</th><th>容量</th><th>类型</th><th>温度</th><th>重分配扇区</th><th>通电时间</th><th>健康</th></tr></thead>
          <tbody>
            ${state.disks
              .map((d) => {
                const h = HEALTH[d.health] || HEALTH.unknown;
                const kind = d.removable ? "移动盘" : d.rotational ? "机械盘" : "固态盘";
                const hours = d.power_on_hours > 0 ? Math.round(d.power_on_hours / 24) + " 天" : "—";
                return `<tr>
                  <td class="mono">${esc(d.name)}</td>
                  <td>${esc(d.model || "—")}<div class="dim mono" style="font-size:11px">${esc(d.serial || "")}</div></td>
                  <td class="mono">${fmtB(d.size_bytes)}</td>
                  <td class="dim">${esc(kind)}</td>
                  <td class="mono">${d.temperature > 0 ? d.temperature + " °C" : "—"}</td>
                  <td class="mono">${d.smartctl ? (d.reallocated ?? "—") : "—"}</td>
                  <td class="mono dim">${hours}</td>
                  <td>
                    <span class="badge dot ${h.cls}">${h.text}</span>
                    ${d.reason ? `<div class="dim" style="font-size:11px;margin-top:4px">${esc(d.reason)}</div>` : ""}
                  </td>
                </tr>`;
              })
              .join("")}
          </tbody>
        </table>
      </div>`;
  }

  draw();
  return () => {};
}
