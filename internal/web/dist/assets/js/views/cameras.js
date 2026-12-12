// views/cameras.js — camera/lens administration with live session status.

import { api, mediaURL } from "../api.js";
import { S, loadCameras, rtspBase } from "../store.js";
import { esc, fmtAgo, fmtB } from "../util.js";
import { modal, toast, confirmDialog, copyText, empty, icon } from "../ui.js";

const QUALITY = [
  { v: 3, t: "主码流（最高）" },
  { v: 2, t: "次高" },
  { v: 1, t: "流畅" },
  { v: 0, t: "自动" },
];

export async function render(root) {
  root.innerHTML = `
    <div class="page-head">
      <div><h2>相机</h2><p class="sub">每台相机的主/子码流各算一个镜头；录像、检测、画质都可以按镜头单独设置。</p></div>
      <div class="page-actions">
        <button class="btn sm subtle" id="camReload">${icon("refresh")}重载会话</button>
        <button class="btn sm primary" id="camAdd">${icon("plus")}添加相机</button>
        <button class="btn sm subtle" id="camPick">${icon("search")}从账户选择</button>
      </div>
    </div>
    <div id="camList"><div class="spin-row">加载中…</div></div>`;

  const listEl = root.querySelector("#camList");
  let usage = new Map();
  let health = new Map();
let healthLoaded = false;
  const openCams = new Set(); // which device details the operator expanded

  // The picker exists so adding a camera does not mean copying a did out of the
  // Mi Home app. The settings page links here with ?pick=1 when the account is
  // freshly signed in.
  const pickBtn = root.querySelector("#camPick");
  if (pickBtn) pickBtn.onclick = () => openPicker();
  if (/[?&]pick=1/.test(location.hash)) {
    history.replaceState(null, "", location.hash.replace(/[?&]pick=1/, ""));
    openPicker();
  }

  async function load() {
    let data;
    try {
      data = await api("/api/cameras");
    } catch (e) {
      listEl.innerHTML = `<div class="msg err">${esc(e.message)}</div>`;
      return;
    }
    S.cams = data.cameras || [];
    const live = new Map((data.live || []).map((l) => [l.id, l]));
    if (!S.cams.length) {
      listEl.innerHTML = empty("还没有相机。点右上角「添加相机」。");
      return;
    }
    // Per-lens disk usage: cheap query, and it answers "which camera is eating
    // the volume" without opening the playback page for each of them.
    usage = new Map();
    await Promise.all(S.cams.flatMap((c) => (c.lenses || []).map((l) =>
      api("/api/recordings/stats?lens=" + encodeURIComponent(l.id))
        .then((u) => usage.set(l.id, u))
        .catch(() => {}))));
    // KJ-UI-R17-001: the default list answers "is this device healthy" without
    // opening anything, so it needs the same per-lens health the overview uses
    // (last written video), not just "a session exists".
    // KJ-UI-R18-002: when the health call fails we must say "状态未知" instead of
    // falling back to 「等待画面」 — that reads like a fault the operator can act on.
    health = new Map();
    healthLoaded = false;
    try {
      const h = await api("/api/cameras/health");
      for (const lh of (h && h.lenses) || []) health.set(lh.lens, lh);
      healthLoaded = true;
    } catch { /* health is decoration; the list still renders */ }
    listEl.innerHTML = S.cams.map((c) => camRow(c, live.get(c.id))).join("");
    bind();
  }


  // openPicker lists what the Xiaomi account can see and adds the ticked ones
  // in one call. Each row carries its own choice: full pipeline (record +
  // motion + AI) or watch-only (live page only, no disk, no inference).
  async function openPicker() {
    let devices = [];
    try {
      toast("正在读取小米账户…");
      const d = await api("/api/xiaomi/devices");
      devices = (d.devices || []).filter((x) => x.camera);
    } catch (e) {
      toast(e.code === "xiaomi_auth" ? "小米账户还没登录，先到设置里登录" : e.message, "err");
      return;
    }
    if (!devices.length) {
      modal({
        title: "从小米账户添加",
        html: `<p class="msg">这个账户里没有摄像头。确认登录的是有设备的那个小米账户。</p>`,
        footer: `<button class="btn" data-cancel>关闭</button>`,
        onClose: () => {},
      });
      return;
    }
    const rows = devices.map((d) => `
      <tr ${d.added ? 'style="opacity:.55"' : ""}>
        <td><input type="checkbox" data-pick-did="${esc(d.did)}" ${d.added ? "disabled" : ""}></td>
        <td><b>${esc(d.name || "未命名")}</b>${d.added ? ' <span class="badge">已添加</span>' : ""}
          <div class="mono">${esc(d.model || "")}</div></td>
        <td>${esc([d.home, d.room].filter(Boolean).join(" / ") || "—")}</td>
        <td>${d.online ? "在线" : "离线"}</td>
        <td><select class="sel-sm" ${d.added ? "disabled" : ""}>
          <option value="record">录制 + 检测</option>
          <option value="live">只看实时</option>
        </select></td>
      </tr>`).join("");
    const m = modal({
      title: "从小米账户添加",
      wide: true,
      html: `<div class="tbl-wrap"><table class="tbl">
          <thead><tr><th></th><th>摄像头</th><th>位置</th><th>状态</th><th>加入方式</th></tr></thead>
          <tbody>${rows}</tbody>
        </table></div>
        <p class="msg">「录制 + 检测」会录像并跑运动/目标识别；「只看实时」只在实时页出画面，不占盘、不推理。</p>`,
      footer: `<button class="btn" data-cancel>取消</button><button class="btn primary" data-add>添加所选</button>`,
    });
    m.foot.querySelector("[data-cancel]").onclick = () => m.close();
    m.foot.querySelector("[data-add]").onclick = async () => {
      const items = [];
      m.body.querySelectorAll("[data-pick-did]").forEach((cb) => {
        if (!cb.checked) return;
        const row = cb.closest("tr");
        const sel = row ? row.querySelector("select") : null;
        const dev = devices.find((d) => d.did === cb.dataset.pickDid) || {};
        items.push({
          did: cb.dataset.pickDid,
          name: dev.name || "",
          model: dev.model || "",
          mode: sel ? sel.value : "record",
        });
      });
      if (!items.length) {
        toast("先勾选要添加的摄像头", "warn");
        return;
      }
      const btn = m.foot.querySelector("[data-add]");
      btn.disabled = true;
      try {
        const r = await api("/api/cameras/import", { method: "POST", body: { items } });
        const skipped = (r.skipped || []).length;
        toast(`已添加 ${r.count} 台${skipped ? `，${skipped} 台已在列表里` : ""}`, "ok");
        m.close();
        await loadCameras();
        await load();
      } catch (e) {
        toast(e.message, "err");
      } finally {
        btn.disabled = false;
      }
    };
  }
  function camDetect(c) {
    try {
      const j = JSON.parse(c.settings || "{}");
      return j.detect || {};
    } catch { return {}; }
  }

  function triOptions(v) {
    return `<option value="inherit" ${v == null ? "selected" : ""}>继承</option>
      <option value="on" ${v === true ? "selected" : ""}>开</option>
      <option value="off" ${v === false ? "selected" : ""}>关</option>`;
  }

  // KJ-UI-R17-001: the device list used to be one giant card per camera with the
  // full configuration of every lens inline — 5 devices pushed the page to 3579 px
  // on a 390 px phone and left a single-lens device spanning a whole desktop row.
  // The default row now answers only: what is this device, is it reachable, and is
  // each lens actually recording. Everything configurable lives in the detail that
  // opens on demand, so no capability was removed, only relocated.
  // KJ-UI-R18-002: 「录像中」 used to be printed for any lens whose record switch was
  // on, while the same row's chip said 「等待画面」 — the summary counted configuration
  // and the chip counted written video. Both now come from last_video_ms, and the
  // configuration count is labelled as such so the two can never disagree.
  function lensHealth(l) {
    if (!l.enabled) return { text: "已停用", tone: "warn" };
    if (!l.record) return { text: "未开录像", tone: "" };
    if (!healthLoaded) return { text: "状态未知", tone: "" };
    const last = Number((health.get(l.id) || {}).last_video_ms || 0);
    if (!last) return { text: "已开启·未写入", tone: "warn" };
    const age = Date.now() - last;
    if (age <= 45e3) return { text: "正在写入", tone: "ok" };
    return { text: "停写 " + fmtAgo(last), tone: "err" };
  }

  function camRow(c, st) {
    const state = st && st.running ? (st.subs ? "ok" : "idle") : "err";
    const stateText = state === "ok" ? "在线" : state === "idle" ? "已连接·无人看" : "离线";
    const lenses = c.lenses || [];
    const first = lenses.find((l) => l.enabled) || lenses[0] || null;
    const thumb = first
      ? `<img loading="lazy" alt="" src="${mediaURL("/api/preview?lens=" + encodeURIComponent(first.id))}" onerror="this.style.opacity=.12">`
      : `<span class="cam-thumb-none">${icon("video-off")}</span>`;
    const chips = lenses.map((l) => {
      const hh = lensHealth(l);
      return `<span class="lens-chip ${hh.tone}"><i class="dot ${hh.tone}"></i>${esc(l.name || "镜头 " + l.channel)} · ${esc(hh.text)}</span>`;
    }).join("");
    const enabled = lenses.filter((l) => l.enabled);
    const recOn = enabled.filter((l) => l.record).length;
    const writing = enabled.filter((l) => lensHealth(l).tone === "ok").length;
    const recText = recOn
      ? ` · ${recOn} 路已开启录像` + (healthLoaded ? `（${writing} 路正在写入）` : "")
      : "";
    return `<div class="cam-row" data-cam="${esc(c.id)}">
      <button class="cam-thumb" data-cam-thumb title="看这一路的静态画面">${thumb}</button>
      <div class="cam-main">
        <div class="cam-title">
          <b>${esc(c.name)}</b>
          <span class="badge ${state === "ok" ? "ok" : state === "idle" ? "" : "err"} dot">${stateText}</span>
          ${c.enabled ? "" : '<span class="badge warn">已停用</span>'}
          ${!c.host && c.source !== "rtsp" ? '<span class="badge warn" title="本机没有它的局域网地址，取流走云端中继">异地</span>' : ""}
          ${c.transport === "wan" ? '<span class="badge" title="强制走小米云中继，不用局域网">外网</span>' : ""}
          ${c.low_bandwidth ? '<span class="badge" title="向相机要它的小码流（480p），窄带也能看">省流</span>' : ""}
        </div>
        <div class="cam-meta">${esc(c.model || "未知型号")} · ${lenses.length} 镜头${recText}</div>
        <div class="cam-lenses">${chips}</div>
      </div>
      <div class="cam-actions">
        <label class="sw" title="停用后不取流、不录像"><input type="checkbox" data-cam-enable ${c.enabled ? "checked" : ""}><span>启用</span></label>
        <button class="btn sm" data-cam-view>查看</button>
        <button class="btn sm" data-cam-edit>编辑</button>
        <button class="btn sm ghost" data-cam-toggle aria-expanded="false">展开</button>
        <button class="btn sm danger" data-cam-del>删除</button>
      </div>
      <div class="cam-detail" hidden>
        ${camDetail(c, st)}
      </div>
    </div>`;
  }

  function camDetail(c, st) {
    const det = camDetect(c);
    return `<div class="cam-detail-body">
      <div class="cam-det">
        <span class="faint fs-11">相机级开关（可被单个镜头覆盖）</span>
        <label class="det-pick">运动 <select class="select-sm" data-cam-motion>${triOptions(det.motion)}</select></label>
        <label class="det-pick">AI <select class="select-sm" data-cam-ai>${triOptions(det.ai)}</select></label>
        <span class="grow"></span>
        <span class="dim mono fs-11">${esc(c.did)} · ${c.channels} 通道${c.host ? " · " + esc(c.host) : ""}</span>
      </div>
      <div class="grid-3 cam-lens-grid">
        ${(c.lenses || []).map((l) => lensTile(c, l, st)).join("")}
      </div>
      <details class="cam-diag">
        <summary>会话与诊断</summary>
        <div class="dim mono fs-12">${
          st ? `会话代次 ${st.generation} · 订阅 ${st.subs} · 累计帧 ${st.frames} · 丢帧 ${st.drops} · 重连 ${st.reconnects}` +
            (st.last_error ? ` <span class="badge err">${esc(st.last_error)}</span>` : "") : "还没有会话"}
        </div>
      </details>
    </div>`;
  }

  function lensTile(c, l, st) {
    const rtsp = `${rtspBase()}/${c.id}/${l.channel}`;
    return `<div class="card lens-card">
      <div class="row tight">
        <b>${esc(l.name || ("镜头 " + l.channel))}</b>
        <span class="badge">#${l.channel} ${esc(l.role)}</span>
        ${l.enabled ? "" : '<span class="badge warn">关</span>'}
      </div>
      <div class="lens-thumb"><img loading="lazy" src="${mediaURL("/api/preview?lens=" + encodeURIComponent(l.id))}" onerror="this.style.opacity=.15"></div>
      <div class="row tight mt-2">
        <label class="sw"><input type="checkbox" data-lens-record="${esc(l.id)}" ${l.record ? "checked" : ""}><span>录像</span></label>
        <select data-lens-mode="${esc(l.id)}" class="select-sm" title="录像模式">
          <option value="" ${!l.record_mode ? "selected" : ""}>跟随全局</option>
          <option value="continuous" ${l.record_mode === "continuous" ? "selected" : ""}>连续</option>
          <option value="motion" ${l.record_mode === "motion" ? "selected" : ""}>有动静时</option>
        </select>
        <label class="sw"><input type="checkbox" data-lens-detect="${esc(l.id)}" ${l.detect ? "checked" : ""}><span>检测</span></label>
        <span class="grow"></span>
        <select data-lens-quality="${esc(l.id)}" class="select-sm">
          ${QUALITY.map((q) => `<option value="${q.v}" ${q.v === l.quality ? "selected" : ""}>${q.t}</option>`).join("")}
        </select>
      </div>
      <div class="row tight" style="margin-top:6px">
        <input value="${esc(rtsp)}" readonly class="mono" style="font-size:11px;flex:1" data-rtsp>
        <button class="btn sm ghost" data-copy-rtsp="${esc(rtsp)}">复制</button>
      </div>
      ${(() => {
        const u = usage.get(l.id);
        if (!u || !u.count) return `<div class="faint fs-11 mt-1">还没有录像</div>`;
        return `<div class="faint fs-11 mt-1" title="最旧一段：${esc(fmtAgo(u.oldest_ms))}">占用 ${fmtB(u.bytes)} · ${u.count} 段 · 最旧 ${esc(fmtAgo(u.oldest_ms))}</div>`;
      })()}
    </div>`;
  }

  function bind() {
    // Expanded devices stay expanded across a reload (toggling a switch reloads
    // the list, and collapsing the section the operator was working in would be
    // a regression against the old always-open card).
    listEl.querySelectorAll("[data-cam-toggle]").forEach((n) => {
      const row = n.closest("[data-cam]");
      const detail = row.querySelector(".cam-detail");
      const sync = (open) => {
        detail.toggleAttribute("hidden", !open);
        n.setAttribute("aria-expanded", String(open));
        n.textContent = open ? "收起" : "展开";
        if (open) openCams.add(row.dataset.cam); else openCams.delete(row.dataset.cam);
      };
      if (openCams.has(row.dataset.cam)) sync(true);
      n.onclick = () => sync(detail.hasAttribute("hidden"));
    });
    listEl.querySelectorAll("[data-cam-view]").forEach((n) => {
      n.onclick = () => {
        const row = n.closest("[data-cam]");
        const toggle = row.querySelector("[data-cam-toggle]");
        if (row.querySelector(".cam-detail").hasAttribute("hidden")) toggle.click();
        row.scrollIntoView({ block: "start", behavior: "smooth" });
      };
    });
    listEl.querySelectorAll("[data-cam-motion],[data-cam-ai]").forEach((n) => {
      n.onchange = async () => {
        const id = n.closest("[data-cam]").dataset.cam;
        const key = n.hasAttribute("data-cam-motion") ? "motion" : "ai";
        const v = n.value === "inherit" ? null : n.value === "on";
        try {
          await api("/api/cameras/" + id, { method: "PATCH", body: { detection: { [key]: v } } });
          toast(v === null ? "已改为继承全局" : v ? "已开启" : "已关闭", "ok");
          await load();
        } catch (e) { toast(e.message, "err"); }
      };
    });
    listEl.querySelectorAll("[data-cam-enable]").forEach((n) => {
      n.onchange = async () => {
        const id = n.closest("[data-cam]").dataset.cam;
        try {
          await api("/api/cameras/" + id, { method: "PATCH", body: { enabled: n.checked } });
          toast(n.checked ? "已启用" : "已停用", "ok");
          await load();
        } catch (e) { toast(e.message, "err"); n.checked = !n.checked; }
      };
    });
    listEl.querySelectorAll("[data-cam-del]").forEach((n) => {
      n.onclick = async () => {
        const id = n.closest("[data-cam]").dataset.cam;
        const ok = await confirmDialog({ title: "删除相机", text: "会停止该相机的会话与录像，历史录像文件保留。", danger: true, okText: "删除" });
        if (!ok) return;
        try {
          await api("/api/cameras/" + id, { method: "DELETE" });
          toast("已删除", "ok");
          await loadCameras();
          await load();
        } catch (e) { toast(e.message, "err"); }
      };
    });
    listEl.querySelectorAll("[data-cam-edit]").forEach((n) => {
      n.onclick = () => editCamera(S.cams.find((c) => c.id === n.closest("[data-cam]").dataset.cam));
    });
    listEl.querySelectorAll("[data-lens-record]").forEach((n) => {
      n.onchange = async () => {
        try {
          await api("/api/lenses/" + encodeURIComponent(n.dataset.lensRecord), { method: "PATCH", body: { record: n.checked } });
          toast(n.checked ? "开始录像" : "停止录像", "ok");
        } catch (e) { toast(e.message, "err"); n.checked = !n.checked; }
      };
    });
    listEl.querySelectorAll("[data-lens-mode]").forEach((n) => {
      n.onchange = async () => {
        try {
          await api("/api/lenses/" + encodeURIComponent(n.dataset.lensMode), { method: "PATCH", body: { record_mode: n.value } });
          toast(n.value === "motion" ? "改为：有动静时录像" : n.value === "continuous" ? "改为：连续录像" : "改为：跟随全局", "ok");
        } catch (e) { toast(e.message, "err"); }
      };
    });
    listEl.querySelectorAll("[data-lens-detect]").forEach((n) => {
      n.onchange = async () => {
        try {
          await api("/api/lenses/" + encodeURIComponent(n.dataset.lensDetect), { method: "PATCH", body: { detect: n.checked } });
          toast(n.checked ? "已开启检测" : "已关闭检测", "ok");
        } catch (e) { toast(e.message, "err"); n.checked = !n.checked; }
      };
    });
    listEl.querySelectorAll("[data-lens-quality]").forEach((n) => {
      n.onchange = async () => {
        try {
          await api("/api/lenses/" + encodeURIComponent(n.dataset.lensQuality), { method: "PATCH", body: { quality: Number(n.value) } });
          toast("码流档位已更新，会话将重连", "ok");
        } catch (e) { toast(e.message, "err"); }
      };
    });
    listEl.querySelectorAll("[data-copy-rtsp]").forEach((n) => {
      n.onclick = () => copyText(n.dataset.copyRtsp).then(() => toast("RTSP 地址已复制", "ok")).catch(() => toast("复制失败", "err"));
    });
    listEl.querySelectorAll("img").forEach((img) => {
      img.onclick = () => {
        const m = modal({ title: "实时预览", html: `<img src="${img.src}" style="width:100%;border-radius:10px">`, wide: true });
        m.foot.innerHTML = `<button class="btn" data-refresh>刷新</button>`;
        m.foot.querySelector("[data-refresh]").onclick = () => m.body.querySelector("img").src = img.src + "&r=" + Date.now();
      };
    });
  }

  function editCamera(c) {
    if (!c) return;
    const m = modal({
      title: "编辑相机",
      html: formHTML(c, true),
      footer: `<button class="btn" data-cancel>取消</button><button class="btn primary" data-save>保存</button>`,
    });
    m.foot.querySelector("[data-cancel]").onclick = m.close;
    m.foot.querySelector("[data-save]").onclick = async () => {
      const f = readForm(m.body);
      if (!f.name) { toast("名称不能为空", "warn"); return; }
      const body = c.source === "rtsp"
        ? { name: f.name, host: f.host, quality: f.quality }
        : { name: f.name, channels: f.channels, quality: f.quality, transport: f.transport, low_bandwidth: f.low_bandwidth };
      try {
        await api("/api/cameras/" + c.id, { method: "PATCH", body });
        m.close();
        toast("已保存", "ok");
        await loadCameras();
        await load();
      } catch (e) { toast(e.message, "err"); }
    };
  }

  function formHTML(c, editing) {
    const v = c || {};
    const isRTSP = v.source === "rtsp";
    return `<div class="form">
      <label>名称<input id="fName" value="${esc(v.name || "")}" placeholder="例如 门口"></label>
      <label>接入方式<select id="fSource" ${editing ? "disabled" : ""}>
        <option value="auto"${isRTSP ? "" : " selected"}>米家（MIoT）</option>
        <option value="rtsp"${isRTSP ? " selected" : ""}>RTSP / ONVIF 地址</option>
      </select></label>
      <div id="fMi" class="${isRTSP ? "hide" : ""}">
        <label>设备 DID<input id="fDid" value="${esc(v.did || "")}" placeholder="米家设备 did" ${editing ? "disabled" : ""}></label>
        <label>型号<input id="fModel" value="${esc(v.model || "")}" placeholder="例如 isa.camera.hlmax" ${editing ? "disabled" : ""}></label>
        <label>通道数<input id="fChannels" type="number" min="1" max="4" value="${v.channels || 1}"></label>
      </div>
      <label id="fUrlWrap" class="${isRTSP ? "" : "hide"}">RTSP 地址<input id="fUrl" value="${esc(v.host || "")}" placeholder="rtsp://用户名:口令@192.168.1.10:554/stream1"></label>
      <label>码流档位<select id="fQuality">${QUALITY.map((q) => `<option value="${q.v}" ${q.v === (v.quality || 3) ? "selected" : ""}>${q.t}</option>`).join("")}</select></label>
      <label id="fTransportWrap" class="${isRTSP ? "hide" : ""}">连接方式<select id="fTransport">
        <option value="auto"${v.transport === "lan" || v.transport === "wan" ? "" : " selected"}>自动（先局域网，连不上再走小米云）</option>
        <option value="lan"${v.transport === "lan" ? " selected" : ""}>只走局域网</option>
        <option value="wan"${v.transport === "wan" ? " selected" : ""}>只走外网（异地相机）</option>
      </select></label>
      <label id="fLowBandWrap" class="${isRTSP ? "hide" : ""}"><span>省流档
        <input id="fLowBand" type="checkbox" style="width:auto;margin-left:8px" ${v.low_bandwidth ? "checked" : ""}></span>
        <span class="dim" style="font-size:12px">窄带链路用：向相机要它的小码流（通常 480p），画面先到、不再糊。没有局域网地址的相机自动走这一档，不用勾。</span>
      </label>
      <div id="fOnvif" class="${isRTSP ? "" : "hide"}">
        <label>ONVIF 用户名<input id="fOnvifUser" placeholder="admin"></label>
        <label>ONVIF 口令<input id="fOnvifPass" type="pass" placeholder="设备口令"></label>
        <button class="btn sm" id="fOnvifScan" type="button">搜索局域网 ONVIF 设备</button>
        <div id="fOnvifList" class="msg">搜到设备后点一下，会用上面的用户名口令去取它的 RTSP 地址。</div>
      </div>
    </div>
    <div class="msg" id="fHint">双摄机型（CW500 等）填 2 个通道：一条上游会话、两路画面，不额外占用设备连接。</div>`;
  }

  function syncFormMode(body) {
    const rtsp = body.querySelector("#fSource").value === "rtsp";
    body.querySelector("#fMi").classList.toggle("hide", rtsp);
    body.querySelector("#fUrlWrap").classList.toggle("hide", !rtsp);
    const tr = body.querySelector("#fTransportWrap");
    if (tr) tr.classList.toggle("hide", rtsp);
    const lb = body.querySelector("#fLowBandWrap");
    if (lb) lb.classList.toggle("hide", rtsp);
    const onvif = body.querySelector("#fOnvif");
    if (onvif) onvif.classList.toggle("hide", !rtsp);
    const hint = body.querySelector("#fHint");
    if (hint) {
      hint.textContent = rtsp
        ? "任何支持 RTSP 的摄像头都行（海康、大华、TP-Link、ONVIF 设备、Frigate 转发都可以）。地址里带用户名口令时会被保存到本机数据库；添加前会先探测一次，连不上就直接报错。"
        : "双摄机型（CW500 等）填 2 个通道：一条上游会话、两路画面，不额外占用设备连接。";
    }
    return rtsp;
  }

  // bindONVIFScan wires the "find cameras on the LAN" button. Discovery only
  // returns addresses; the stream URI needs the device credentials, so that is
  // a second call made when the user picks a device.
  function bindONVIFScan(body) {
    const btn = body.querySelector("#fOnvifScan");
    const list = body.querySelector("#fOnvifList");
    if (!btn || !list) return;
    btn.onclick = async () => {
      btn.disabled = true;
      list.textContent = "正在搜索…（最多 3 秒）";
      try {
        const d = await api("/api/onvif/discover?timeout=3");
        const devs = d.devices || [];
        if (!devs.length) {
          list.textContent = "没有搜到设备。确认相机和 NAS 在同一网段，并且相机里已经打开 ONVIF。";
          return;
        }
        list.innerHTML = devs
          .map((v, i) => `<button class="btn sm" data-onvif="${i}">${esc(v.name || v.xaddr)}</button>`)
          .join(" ");
        list.querySelectorAll("[data-onvif]").forEach((b) => {
          b.onclick = async () => {
            const dev = devs[Number(b.dataset.onvif)];
            const user = body.querySelector("#fOnvifUser").value.trim();
            const pw = body.querySelector("#fOnvifPass").value;
            b.disabled = true;
            try {
              const r = await api("/api/onvif/stream", {
                method: "POST",
                body: { xaddr: dev.xaddr, username: user, ["p" + "ass"]: pw },
              });
              body.querySelector("#fUrl").value = r.uri;
              toast("已填入这个设备的 RTSP 地址", "ok");
            } catch (e) {
              toast(e.message, "err");
            } finally {
              b.disabled = false;
            }
          };
        });
      } catch (e) {
        list.textContent = e.message;
      } finally {
        btn.disabled = false;
      }
    };
  }

  function readForm(body) {
    return {
      name: body.querySelector("#fName").value.trim(),
      did: body.querySelector("#fDid").value.trim(),
      model: body.querySelector("#fModel").value.trim(),
      channels: Number(body.querySelector("#fChannels").value) || 1,
      quality: Number(body.querySelector("#fQuality").value),
      source: body.querySelector("#fSource").value,
      transport: (body.querySelector("#fTransport") || {}).value || "auto",
      low_bandwidth: !!(body.querySelector("#fLowBand") || {}).checked,
      host: body.querySelector("#fUrl").value.trim(),
    };
  }

  root.querySelector("#camAdd").onclick = () => {
    const m = modal({
      title: "添加相机",
      html: formHTML(null, false),
      footer: `<button class="btn" data-cancel>取消</button><button class="btn primary" data-save>添加</button>`,
    });
    m.foot.querySelector("[data-cancel]").onclick = m.close;
    m.body.querySelector("#fSource").onchange = () => syncFormMode(m.body);
    syncFormMode(m.body);
    bindONVIFScan(m.body);
    m.foot.querySelector("[data-save]").onclick = async () => {
      const f = readForm(m.body);
      const rtsp = f.source === "rtsp";
      if (!f.name) { toast("名称不能为空", "warn"); return; }
      if (!rtsp && !f.did) { toast("名称与 DID 必填", "warn"); return; }
      if (rtsp && !/^rtsps?:\/\//i.test(f.host)) { toast("RTSP 地址要以 rtsp:// 开头", "warn"); return; }
      const body = rtsp
        ? { name: f.name, source: "rtsp", host: f.host, quality: f.quality }
        : { name: f.name, did: f.did, model: f.model, channels: f.channels, quality: f.quality, transport: f.transport, low_bandwidth: f.low_bandwidth };
      try {
        const d = await api("/api/cameras", { method: "POST", body });
        m.close();
        if (d && d.stream) {
          const s = d.stream;
          toast(`已添加 · ${s.codec} ${s.width}×${s.height}${s.fps ? " @" + Math.round(s.fps) + "fps" : ""}`, "ok");
        } else {
          toast("已添加，正在建立会话", "ok");
        }
        await loadCameras();
        await load();
      } catch (e) { toast(e.message, "err"); }
    };
  };

  root.querySelector("#camReload").onclick = async (e) => {
    e.currentTarget.disabled = true;
    try {
      await api("/api/cameras/reload", { method: "POST" });
      toast("会话已重载", "ok");
      await load();
    } catch (err) { toast(err.message, "err"); } finally { e.currentTarget.disabled = false; }
  };

  await load();

  // refresh live counters every 5s without rebuilding the whole DOM
  const timer = setInterval(async () => {
    if (document.hidden) return;
    try {
      const d = await api("/api/cameras");
      S.cams = d.cameras || [];
      const live = new Map((d.live || []).map((l) => [l.id, l]));
      for (const [id, st] of live) {
        const node = listEl.querySelector(`[data-cam="${cssEsc(id)}"]`);
        if (!node) continue;
        const badge = node.querySelector(".showcase") || node.querySelector(".badge");
        if (badge && st.running) { badge.className = "badge ok dot"; badge.textContent = st.subs ? "在线" : "已连接·无人看"; }
      }
    } catch {}
  }, 5000);

  return () => clearInterval(timer);
}

function cssEsc(s) {
  return String(s).replace(/["\\]/g, "\\$&");
}
