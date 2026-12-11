// views/overview.js — dashboard: health, storage forecast, 24h activity, lens status.
//
// Deliberately no video here: an overview that transcodes four streams is the most
// expensive page in the app and the least useful one while it is not being watched.

import { api, mediaURL } from "../api.js";
import { S, lensList, liveStats, lensName } from "../store.js";
import { esc, fmtB, fmtHM, fmtAgo, labelOf, colorOf } from "../util.js";
import { empty, icon } from "../ui.js";
import { navigate } from "../router.js";

export async function render(root) {
  root.innerHTML = `<div class="stats">${[1, 2, 3, 4, 5, 6].map(() => `<div class="stat"><div class="skeleton" style="width:60%"></div><div class="skeleton" style="height:26px;margin-top:8px"></div></div>`).join("")}</div>`;

  let info, stats, events24, tok, ai, store, cfg, media, openAlerts;
  try {
    [info, stats, events24, tok, ai, store, cfg, media, openAlerts] = await Promise.all([
      api("/api/system/info"),
      api("/api/recordings/stats").catch(() => null),
      api(`/api/events?from=${Date.now() - 86400e3}&limit=300`).catch(() => ({ events: [] })),
      api("/api/system/xiaomi").catch(() => null),
      api("/api/ai/status").catch(() => null),
      api("/api/storage").catch(() => null),
      api("/api/settings").catch(() => null),
      // "Online" and "recording" are different questions: /api/system/info
      // only knows about sessions, and a camera with a session writes nothing.
      api("/api/cameras/health").catch(() => null),
      api("/api/alerts?open=1&limit=20").catch(() => null),
    ]);
  } catch (e) {
    root.innerHTML = `<div class="empty">${icon("alert")}<b>加载失败</b><span>${esc(e.message)}</span></div>`;
    return;
  }
  if (cfg) S.cfg = cfg;            // the storage card reads retain_days / water_percent

  const counts = info.counts || {};
  const live = info.live || [];
  const running = live.filter((x) => x.running).length;
  const evs = events24.events || [];
  const personCount = evs.filter((e) => e.type === "person").length;
  const healthLens = (id) => {
    for (const c of (media && media.report && media.report.cameras) || []) {
      for (const l of c.lenses || []) if (l.lens === id) return l;
    }
    return null;
  };

  // daily growth → days left, based on the oldest segment we still keep.
  const now = Date.now();
  const days = stats && stats.oldest_ms ? Math.max(1, (now - stats.oldest_ms) / 86400e3) : 0;
  const perDay = (store && store.bytes_per_day) || (stats && days ? stats.bytes / days : 0);
  const free = (info.recordings || {}).free_bytes || 0;
  const total = (info.recordings || {}).total_bytes || 0;
  const daysLeft = (store && store.days_left) || (perDay > 0 ? free / perDay : 0);
  const usedPct = total ? (100 * (total - free)) / total : 0;
  const recPath = (store && store.recordings && store.recordings.path) || (info.recordings || {}).path || "";
  const water = S.cfg ? S.cfg.water_percent : 85;

  const tokenOk = tok && tok.has_refresh;
  const tokenLeft = tok && tok.remaining_sec ? Math.round(tok.remaining_sec / 3600) : 0;

  const aiReady = ai && ai.enabled && ai.ready !== false;
  const motionOn = !!(info.motion_enabled ?? (S.cfg && S.cfg.motion_enabled));
  const health = [
    { k: "小米凭据", ok: tokenOk, text: tokenOk ? `自动续期 · 剩 ${tokenLeft}h` : (tok && tok.has_token ? `无 refresh，剩 ${tokenLeft}h` : "未配置") },
    { k: "AI 检测", ok: aiReady, text: aiReady ? `${ai.runtime || "ONNX"} · ${ai.fps}fps · ${ai.classes ? ai.classes.length : 0} 类` : (ai && (ai.error || "未启用")) || "未启用" },
    { k: "运动检测", ok: motionOn, text: motionOn ? "运行中" : "已关闭" },
    { k: "RTSP", ok: !!info.rtsp_addr, text: info.rtsp_addr || "未监听" },
    { k: "磁盘水位", ok: usedPct < water, text: `已用 ${usedPct.toFixed(1)}% / 阈值 ${water}%` },
    { k: "在线会话", ok: running === live.length && live.length > 0, text: `${running}/${live.length}` },
  ];

  // Banners only for things that need the operator today. A dashboard that
  // shouts every day gets ignored, so each one names the action to take.
  const minFree = (S.cfg ? S.cfg.min_free_gb : 20) * 1e9;
  const banners = [];
  if (free && free < minFree) {
    banners.push(["err", `磁盘只剩 ${fmtB(free)}，低于保留的下限 ${fmtB(minFree)}；超出保留期的录像会被自动清理，请检查保留天数或扩容。`, "/settings"]);
  } else if (usedPct >= water) {
    banners.push(["warn", `磁盘已用 ${usedPct.toFixed(1)}%，到了水位 ${water}%，正在按最旧优先删除录像。`, "/settings"]);
  }
  if (live.length && running < live.length) {
    banners.push(["warn", `${live.length - running} 路镜头当前没有取到画面，检查相机是否断电或被其它 App 抢占会话。`, "/live"]);
  }
  if (ai && ai.enabled && ai.ready === false) {
    banners.push(["warn", `AI 检测开着但没跑起来：${ai.error || "运行库或模型缺失"}。`, "/settings"]);
  }
  if (tok && tok.has_token && !tokenOk && tokenLeft < 48) {
    banners.push(["warn", `小米凭据将在 ${tokenLeft} 小时内失效且没有 refresh token，过期后无法新开取流。`, "/settings"]);
  }
  // An open alert used to live only in 设置 → 维护. A recording that stopped
  // is the one condition the dashboard must never hide: every other card on
  // this page still says "online" while nothing is being written.
  const openList = (openAlerts && openAlerts.alerts) || [];
  const gapList = openList.filter((a) => a.kind === "record_gap");
  const offList = openList.filter((a) => a.kind === "camera_offline");
  if (gapList.length) {
    const who = gapList.map((a) => lensName(a.subject)).filter(Boolean).slice(0, 3).join("、");
    banners.push(["err", `${gapList.length} 个镜头正在停录${who ? `（${who}）` : ""}：摄像头可能在线，但录像没有写入。`, "/settings?sec=maint"]);
  }
  if (offList.length) {
    banners.push(["warn", `${offList.length} 个设备有未恢复的离线告警。`, "/settings?sec=maint"]);
  }
  // /api/system/info reports version as a build object, not a string.
  const verRaw = info.version;
  const verText = verRaw && typeof verRaw === "object"
    ? [verRaw.version || verRaw.tag || "", verRaw.commit || ""].filter(Boolean).join(" · ") || "dev"
    : String(verRaw || "dev");
  const upSec = info.uptime_sec || 0;
  const upText = upSec >= 86400
    ? `${Math.floor(upSec / 86400)} 天 ${Math.floor((upSec % 86400) / 3600)} 小时`
    : `${Math.floor(upSec / 3600)} 小时 ${Math.floor((upSec % 3600) / 60)} 分`;

  const bannerHTML = banners.map(([kind, text, to]) =>
    `<a class="banner ${kind}" href="#${to}">${icon(kind === "err" ? "alert" : "warn")}<span>${esc(text)}</span></a>`).join("");

  const statCards = [
    { icon: "cameras", k: "相机 / 镜头", v: `${counts.cameras || 0} / ${counts.lenses || 0}`, s: `${running} 路在线`, to: "/cameras" },
    { icon: "events", k: "近 24 小时事件", v: `${evs.length}${evs.length >= 300 ? "+" : ""}`, s: `其中人 ${personCount} 次`, to: "/events" },
    { icon: "disk", k: "录像占用", v: fmtB(store ? store.bytes : (stats ? stats.bytes : 0)), s: `${(store ? store.segments : (stats ? stats.count : 0))} 段 · 约 ${fmtB(perDay)}/天`, to: "/playback" },
    { icon: "clock", k: "剩余空间", v: fmtB(free), s: daysLeft ? `约可录 ${Math.floor(daysLeft)} 天` : "—", to: "/settings?sec=rec" },
    { icon: "check", k: "事件总数", v: String(counts.events || 0), s: `${(info.storage && info.storage.count) || 0} 个录像段`, to: "/events" },
    { icon: "refresh", k: "运行时长", v: esc(upText), s: esc(verText), to: "/settings?sec=about" },
  ];

  root.innerHTML = `
    <div class="page-head">
      <div><h2>概览</h2><p class="sub">今天的健康状态、存储余量和最近的动静。点卡片、镜头或事件进到对应页面。</p></div>
      <div class="page-actions">
        <a class="btn subtle sm" href="#/events">${icon("events")}全部事件</a>
        <a class="btn sm" href="#/live">${icon("live")}看实时</a>
      </div>
    </div>
    ${bannerHTML}
    <div class="stats">
      ${statCards.map((c) => `<div class="stat clickable"${c.to ? ` data-go="${esc(c.to)}"` : ""}><div class="k">${icon(c.icon)}${esc(c.k)}</div>
        <div class="v" title="${esc(c.v)}">${c.v}</div><div class="s">${esc(c.s)}</div></div>`).join("")}
    </div>

    <div class="grid-2">
      <div class="card">
        <div class="card-head"><h3>${icon("events")}近 24 小时活动</h3><span class="sub">按事件类型堆叠</span></div>
        <canvas id="ovChart" role="img" aria-label="近 24 小时事件柱状图" height="168" style="width:100%;height:168px"></canvas>
        <div class="tl-legend">
          ${["person", "vehicle", "pet", "motion"].map((t) => `<span><i style="background:${colorOf(t)}"></i>${labelOf(t)}</span>`).join("")}
          <span class="grow"></span><span>每小时一列，悬停看明细</span>
        </div>
      </div>
      <div class="card">
        <div class="card-head"><h3>${icon("disk")}存储</h3><span class="sub"><a href="#/settings?sec=rec">调整</a></span></div>
        <div class="kv">
          <dt>录像目录</dt><dd><small class="mono">${esc(recPath || "-")}</small></dd>
          <dt>总容量</dt><dd class="num">${fmtB(total)}</dd>
          <dt>已用</dt><dd class="num">${fmtB(total - free)} <span class="dim">(${usedPct.toFixed(1)}%)</span></dd>
          <dt>保留策略</dt><dd class="num">${S.cfg ? S.cfg.retain_days : "-"} 天${S.cfg && S.cfg.retain_days === 0 ? "（永久）" : ""}</dd>
          <dt>最旧录像</dt><dd>${store && store.oldest_ms ? fmtAgo(store.oldest_ms) : "-"}</dd>
        </div>
        <div class="meter ${usedPct >= water ? "err" : usedPct >= water * 0.9 ? "warn" : ""}"><div style="width:${Math.min(100, usedPct).toFixed(1)}%"></div></div>
        ${store && store.lenses && store.lenses.length ? `<div class="table-wrap"><table class="tbl tight">
          <thead><tr><th>镜头</th><th class="num">占用</th><th class="num">段</th><th class="num">最旧</th></tr></thead><tbody>
          ${store.lenses.map((l) => `<tr><td>${esc(lensName(l.lens))}</td><td class="num">${fmtB(l.bytes)}</td><td class="num">${l.count}</td><td class="num">${l.oldest_ms ? fmtAgo(l.oldest_ms) : "-"}</td></tr>`).join("")}
        </tbody></table></div>` : ""}
      </div>
    </div>

    <div class="section-title">${icon("check")}系统状态</div>
    <div class="card">
      <div class="grid-3">
        ${health.map((h) => `<div class="hstat"><span class="k">${esc(h.k)}</span>
          <span class="pill ${h.ok ? "ok" : "warn"}">${h.ok ? "正常" : "注意"}</span>
          <span class="v">${esc(h.text)}</span></div>`).join("")}
      </div>
    </div>

    <div class="section-title">${icon("cameras")}镜头状态 <span class="sub">点击进入实时画面</span></div>
    <div class="card flush">
      <div class="table-wrap">
        <table class="tbl">
          <thead><tr><th>镜头</th><th>状态</th><th class="num">已采样帧</th><th class="num">丢帧</th><th class="num">近 24h 事件</th><th>录制</th></tr></thead>
          <tbody>
            ${lensList().map(({ id, name, cam, lens }) => {
              const st = liveStats(cam.id);
              const ms = (info.motion || []).find((m) => m.lens === id);
              const up = st && st.running;
              const todayCount = evs.filter((e) => e.lens_id === id).length;
              return `<tr data-open="${esc(id)}" class="clickable">
                <td><b>${esc(name)}</b><div class="dim">${esc(cam.name)} · 通道 ${lens.channel}</div></td>
                <td><span class="pill ${up ? "ok live" : "err"}">${up ? "在线" : "离线"}</span></td>
                <td class="num mono">${ms ? (ms.frames || 0).toLocaleString("zh-CN") : "-"}</td>
                <td class="num mono">${st ? st.drops || 0 : "-"}</td>
                <td class="num">${todayCount}</td>
                <td>${(() => {
                  if (!lens.record) return `<span class="dim">不录</span>`;
                  const h = healthLens(id);
                  if (!h) return `<span class="dim">录制</span>`;
                  const writing = h.recording && h.last_write_ms && Date.now() - h.last_write_ms < 90e3;
                  const label = writing ? "录像中" : (h.recording ? "等待关键帧" : "未写入");
                  return `<span class="pill ${writing ? "ok" : "warn"}">${label}</span>${lens.detect ? ` <span class="dim">检测</span>` : ""}`;
                })()}</td>
              </tr>`;
            }).join("") || `<tr><td colspan="6">${empty("还没有相机")}</td></tr>`}
          </tbody>
        </table>
      </div>
    </div>

    <div class="section-title">${icon("clock")}最近事件 <span class="sub">点击查看详情</span></div>
    <div class="ev-grid" id="ovRecent">
      ${evs.slice(0, 8).map((e) => `<div class="ev-card" data-ev="${e.id}" style="--type-color:${colorOf(e.type)}">
        <div class="ev-shot"><img loading="lazy" decoding="async" src="${mediaURL(`/api/events/${e.id}/thumb?w=480`)}" srcset="${mediaURL(`/api/events/${e.id}/thumb?w=480`)} 480w, ${mediaURL(`/api/events/${e.id}/thumb`)} 960w" sizes="(max-width: 720px) 45vw, 232px" alt="" onerror="this.parentNode.classList.add('missing')"><span class="ev-shot-ph">无快照</span></div>
        <div class="meta"><span><b>${esc(labelOf(e.type))}</b> · ${esc(lensName(e.lens_id))}</span><span>${fmtHM(e.start_ms)}</span></div>
      </div>`).join("") || empty("最近 24 小时没有事件")}
    </div>`;

  drawChart(document.getElementById("ovChart"), evs);

  root.querySelectorAll("[data-open]").forEach((n) => n.addEventListener("click", () => navigate("/live", { lens: n.dataset.open })));
  root.querySelectorAll("[data-go]").forEach((n) => n.addEventListener("click", () => {
    const [path, qs] = n.dataset.go.split("?");
    const q = Object.fromEntries(new URLSearchParams(qs || ""));
    navigate(path, q);
  }));
  root.querySelectorAll("[data-ev]").forEach((n) => n.addEventListener("click", () => navigate("/events", { id: n.dataset.ev })));
}

// Stacked bars per hour with a light grid and a hover readout. Canvas rather
// than DOM: 24 bars × up to 5 types would be 120 nodes repainted every visit.
function drawChart(canvas, events) {
  if (!canvas) return;
  const css = getComputedStyle(document.documentElement);
  const colLine = css.getPropertyValue("--line").trim() || "#232c39";
  const colFaint = css.getPropertyValue("--faint").trim() || "#7d8b9c";
  const colSurface = css.getPropertyValue("--surface-3").trim() || "#1d2531";
  const colText = css.getPropertyValue("--text").trim() || "#e7edf5";

  const now = Date.now();
  const buckets = 24;
  const start = now - buckets * 3600e3;
  const rows = Array.from({ length: buckets }, () => ({}));
  for (const e of events) {
    const i = Math.floor((e.start_ms - start) / 3600e3);
    if (i < 0 || i >= buckets) continue;
    rows[i][e.type] = (rows[i][e.type] || 0) + 1;
  }
  const totals = rows.map((r) => Object.values(r).reduce((a, b) => a + b, 0));
  const max = Math.max(1, ...totals);

  let hover = -1;
  let geo = { w: 0, h: 0, padT: 10, padB: 20, bw: 0 };

  const paint = () => {
    const dpr = Math.min(2, window.devicePixelRatio || 1);
    const w = canvas.clientWidth || 600, h = canvas.clientHeight || 168;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
    }
    const c = canvas.getContext("2d");
    c.setTransform(dpr, 0, 0, dpr, 0, 0);
    c.clearRect(0, 0, w, h);

    const padT = 10, padB = 20;
    const plotH = h - padT - padB;
    const bw = w / buckets;
    geo = { w, h, padT, padB, bw };

    // horizontal grid + right-aligned counts
    c.font = "10px " + (css.getPropertyValue("--font-sans").trim() || "sans-serif");
    c.textBaseline = "middle";
    for (const f of [0, 0.5, 1]) {
      const y = padT + plotH * (1 - f);
      c.strokeStyle = colLine;
      c.globalAlpha = f === 0 ? 1 : 0.55;
      c.beginPath(); c.moveTo(0, y + 0.5); c.lineTo(w, y + 0.5); c.stroke();
      c.globalAlpha = 1;
      if (f > 0) {
        c.fillStyle = colFaint;
        c.textAlign = "left";
        c.fillText(String(Math.round(max * f)), 2, y - 6);
      }
    }

    // bars
    for (let i = 0; i < buckets; i++) {
      let y = padT + plotH;
      for (const t of Object.keys(rows[i])) {
        const v = rows[i][t];
        const bh = (v / max) * plotH;
        c.fillStyle = colorOf(t);
        c.globalAlpha = hover === -1 || hover === i ? 1 : 0.45;
        c.fillRect(i * bw + 1.5, y - bh, Math.max(1, bw - 3), bh);
        y -= bh;
      }
      if (hover === i) {
        c.globalAlpha = 1;
        c.strokeStyle = colText;
        c.globalAlpha = 0.25;
        c.strokeRect(i * bw + 0.5, padT, bw - 1, plotH);
        c.globalAlpha = 1;
      }
    }

    // hour ticks every 4 buckets
    c.fillStyle = colFaint;
    c.textAlign = "left";
    for (let i = 0; i < buckets; i += 4) {
      c.fillText(fmtHM(start + i * 3600e3), i * bw + 2, h - padB / 2);
    }

    // hover readout
    if (hover >= 0) {
      const parts = Object.entries(rows[hover]).sort((a, b) => b[1] - a[1]);
      const line1 = `${fmtHM(start + hover * 3600e3)} · ${totals[hover]} 条`;
      const line2 = parts.length ? parts.map(([t, v]) => `${labelOf(t)} ${v}`).join("  ") : "没有事件";
      c.font = "11px " + (css.getPropertyValue("--font-sans").trim() || "sans-serif");
      const tw = Math.max(c.measureText(line1).width, c.measureText(line2).width) + 16;
      const bx = Math.min(w - tw - 2, Math.max(2, hover * bw + bw / 2 - tw / 2));
      const by = padT + 2;
      c.fillStyle = colSurface;
      c.globalAlpha = 0.96;
      c.fillRect(bx, by, tw, 34);
      c.globalAlpha = 1;
      c.fillStyle = colText;
      c.textBaseline = "middle";
      c.fillText(line1, bx + 8, by + 11);
      c.fillStyle = colFaint;
      c.fillText(line2, bx + 8, by + 25);
    }
  };

  paint();
  canvas.addEventListener("mousemove", (e) => {
    const r = canvas.getBoundingClientRect();
    const i = Math.floor((e.clientX - r.left) / (geo.bw || 1));
    const next = i >= 0 && i < buckets ? i : -1;
    if (next !== hover) { hover = next; paint(); }
  });
  canvas.addEventListener("mouseleave", () => { if (hover !== -1) { hover = -1; paint(); } });
  const ro = new ResizeObserver(() => paint());
  ro.observe(canvas);
}
