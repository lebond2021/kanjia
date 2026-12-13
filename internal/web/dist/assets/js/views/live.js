// views/live.js — multi-camera live wall with per-tile stream control.
//
// Streams are owned by streams.js, not by this view: leaving the page moves the
// <video> elements off-screen and keeps them playing, so coming back is instant
// instead of a fresh four-way negotiation.

import { S, lensList, liveStats } from "../store.js";
import { esc } from "../util.js";
import { modal, toast, icon } from "../ui.js";
import { api, token } from "../api.js";
import { snapshot, supportsHEVC } from "../player.js";
import { pool } from "../streams.js";
import { createCarousel, renderDots, pauseOnHover } from "../carousel.js";

export function render(root, query = {}) {
  // debug handle: the pool owns the players, so tests and the console need a
  // way to ask which rung each one settled on
  window.__pool = pool;
  const lenses = lensList();
  if (!lenses.length) {
    root.innerHTML = `<div class="empty">还没有相机，先去「相机」页添加一台。</div>`;
    return;
  }

  // The wall is a selection of logical lenses, paginated by layout capacity
  // (KJ-UI-R19-001). Capacity is 1/2/4/6/9/16 or "auto" by how many lenses are
  // selected — a recording flag never decides whether a lens can be watched.
  const CAPS = [1, 2, 4, 6, 9, 16];
  // How many lenses may hold a live connection at once. Each stream keeps one
  // HTTP/1.1 connection open for its whole life, and this origin gets six; a
  // page that starts six media streams plus the event stream can no longer call
  // its own API at all (measured in production, KJ-UI-R19-002). Four leaves
  // headroom for the API and the event stream; the rest wait their turn with an
  // explicit 等待资源 tile instead of a silent stall. This is bounded
  // degradation, not six simultaneous streams.
  const MEDIA_BUDGET = 4;
  const autoCap = (n) => (n <= 1 ? 1 : n === 2 ? 2 : n <= 4 ? 4 : n <= 6 ? 6 : n <= 9 ? 9 : 16);
  const allIDs = lenses.map((l) => l.id);
  const byID = new Map(lenses.map((l) => [l.id, l]));
  const loadSel = (ids) => {
    let stored = [];
    try { stored = JSON.parse(localStorage.getItem("kanjia_live_sel") || "[]"); } catch { stored = []; }
    const seen = new Set();
    const kept = (Array.isArray(stored) ? stored : [])
      .filter((id) => ids.includes(id) && !seen.has(id) && seen.add(id));
    return kept.length ? kept : ids.slice(0, 6);
  };
  let sel = loadSel(allIDs);
  let layoutMode = localStorage.getItem("kanjia_live_layout") || "auto";
  if (layoutMode !== "auto" && !CAPS.includes(Number(layoutMode))) layoutMode = "auto";
  let page = Math.max(0, Number(localStorage.getItem("kanjia_live_page") || 0) || 0);
  const capNow = () => (layoutMode === "auto" ? autoCap(sel.length) : Number(layoutMode));
  let solo = query.lens && lenses.find((l) => l.id === query.lens) ? query.lens : "";

  let muted = localStorage.getItem("kanjia_live_muted") !== "0";
// Level-three numbers (size, bytes, subscriptions, drops) stay available but off
// by default: KJ-UI-R17-002. Persisted so a diagnostic session survives a reload.
let diag = localStorage.getItem("kanjia_live_diag") === "1";
  let mode = localStorage.getItem("kanjia_live_mode") === "carousel" ? "carousel" : "grid";
  let carouselSec = clampSec(localStorage.getItem("kanjia_live_carousel_sec"));
  let active = 0;
  let carousel = null;
  let monitoring = false;

  // lensID -> { entry, onState }. The pool owns the element; this map only
  // remembers what this view borrowed.
  const entries = new Map();
  const tiles = new Map();   // lensID -> {nodes}
  const rtcSet = new Set();  // tiles handed over to a peer connection

  root.innerHTML = `
    <div class="page-head">
      <div><h2>实时</h2><p class="sub">低延迟 fMP4 直播；单画面看细节，宫格看全局。切换页面画面不会断，键盘 1–9 选镜头，Esc 回宫格。</p></div>
      <div class="page-actions">
        <span class="badge" id="lvCodec"></span>
        <span class="badge" id="lvCount"></span>
      </div>
    </div>
    <div class="toolbar">
      <label class="toolbar-field"><span>布局</span>
        <select id="lvLayout">
          <option value="auto">自动（按镜头数）</option>
          <option value="1">单画面</option>
          <option value="2">2 宫格</option>
          <option value="4">4 宫格</option>
          <option value="6">6 宫格</option>
          <option value="9">9 宫格</option>
          <option value="16">16 宫格</option>
        </select>
      </label>
      <button class="btn ghost sm" id="lvPick">${icon("cameras")}选择镜头</button>
      <span class="pager hide" id="lvPager">
        <button class="btn ghost sm" data-pg="-1" aria-label="上一页">‹</button>
        <span class="pager-text" id="lvPageText"></span>
        <button class="btn ghost sm" data-pg="1" aria-label="下一页">›</button>
      </span>
      <button class="btn ghost sm" id="lvMonitor">${icon("expand")}监看</button>
      <button class="btn ghost sm" id="lvMute">${icon("volume")}${muted ? "全部静音" : "全部有声"}</button>
      <button class="btn ghost sm" id="lvReload">${icon("refresh")}重新连接</button>
      <button class="btn ghost sm" id="lvDiag" aria-pressed="false" title="显示每一路的尺寸、累计字节、订阅与丢帧">诊断</button>
      <span class="grow"></span>
      <label class="toolbar-field"><span>画质</span>
        <select id="lvQuality">
          <option value="auto">自动（按网速）</option>
          <option value="720">720p 转码（省流）</option>
          <option value="480">480p 转码</option>
          <option value="hevc">原画 HEVC 直通</option>
        </select>
      </label>
    </div>
    <div class="grid-live" id="lvGrid"></div>
    <div class="monitor-bar" id="lvMonBar">
      <div class="seg" id="lvMonMode" role="group" aria-label="监看布局">
        <button data-m="grid">四宫格</button>
        <button data-m="carousel">轮播</button>
      </div>
      <label class="mono-sec">每路
        <select id="lvMonSec">${[8, 12, 20, 30].map((n) => `<option value="${n}" ${n === carouselSec ? "selected" : ""}>${n} 秒</option>`).join("")}</select>
      </label>
      <div class="mono-dots" id="lvDots"></div>
      <span class="grow"></span>
      <button class="btn sm ghost" id="lvMonExit">退出监看</button>
    </div>`;

  const grid = root.querySelector("#lvGrid");
  const codecBadge = root.querySelector("#lvCodec");
  const qualitySel = root.querySelector("#lvQuality");
  const monBar = root.querySelector("#lvMonBar");
  const dots = root.querySelector("#lvDots");
  const cfgCodec = (S.cfg && S.cfg.live_codec) === "hevc" ? "hevc" : "h264";
  const cfgHeight = (S.cfg && S.cfg.live_height) || 720;
  let quality = localStorage.getItem("kanjia_live_quality") || (cfgCodec === "hevc" ? "hevc" : String(cfgHeight));
  if (![...qualitySel.options].some((o) => o.value === quality)) quality = "720";
  qualitySel.value = quality;
  const badgeText = () => (quality === "hevc" ? "原画 HEVC" : quality === "auto" ? "自动 · " + autoHeight + "p" : quality + "p 转码");
  let autoHeight = 720;
  codecBadge.textContent = badgeText();

  const streamOpts = () => {
    if (quality === "hevc") return { codec: "hevc", height: 0 };
    // adaptive starts on the 720 rung and walks the ladder from there
    if (quality === "auto") return { codec: "h264", height: 720, adaptive: true };
    return { codec: "h264", height: Number(quality) || 720 };
  };

  qualitySel.onchange = () => {
    quality = qualitySel.value;
    localStorage.setItem("kanjia_live_quality", quality);
    codecBadge.textContent = badgeText();
    // A different codec/height is a different stream: the pooled one cannot be
    // reused, so drop them and let the next mount open the new quality.
    for (const { entry } of entries.values()) pool.stopOne(entry.key);
    entries.clear();
    mountTiles();
  };

  function tilesFor() {
    if (solo) return lenses.filter((l) => l.id === solo);
    if (mode === "carousel") return lenses;
    const cap = capNow();
    const maxPage = Math.max(0, Math.ceil(sel.length / cap) - 1);
    if (page > maxPage) page = maxPage;
    return sel.slice(page * cap, page * cap + cap)
      .map((id) => byID.get(id)).filter(Boolean);
  }

  function pages() {
    const cap = capNow();
    return Math.max(1, Math.ceil(sel.length / cap));
  }

  function shouldStream(l, i) {
    if (rtcSet.has(l.id)) return false;
    if (mode !== "carousel" || solo) return true;
    const n = lenses.length;
    return i === active || i === (active + 1) % n;
  }

  // PTZ is cloud-only and model dependent: the MIoT spec of a camera either has
  // preset recall / calibration or it does not (raw pan-tilt lives on the P2P
  // motor channel, which the streaming library does not expose). The button is
  // therefore shown only when the device answers the capability probe.
  const ptzCaps = new Map();

  async function setupPTZ(btn, l) {
    if (!btn) return;
    let caps = ptzCaps.get(l.id);
    if (caps === undefined) {
      try {
        caps = await api("/api/ptz/" + encodeURIComponent(l.id));
      } catch {
        caps = { supported: false };
      }
      ptzCaps.set(l.id, caps);
    }
    if (!caps.supported) return;
    btn.classList.remove("hide");
    btn.onclick = () => openPTZ(l, caps);
  }

  function openPTZ(l, caps) {
    const m = modal({
      title: `云台 · ${l.name}`,
      html: `<div class="form">
        <div>
          <div class="dim mb-2">预置位（先在米家 App 里摆好位置并保存）</div>
          <div class="row" id="ptzPresets">
            ${[0, 1, 2, 3, 4].map((n) => `<button class="btn sm ${caps.active_preset === n ? "on" : ""}" data-preset="${n}">${n === 0 ? "原位" : "位置 " + n}</button>`).join("")}
          </div>
        ${caps.move ? `<div>
          <div class="dim mb-2">方向盘（每次转一小步）</div>
          <div class="ptz-pad">
            <button class="btn sm" data-move="up" title="向上">▲</button>
            <button class="btn sm" data-move="left" title="向左">◀</button>
            <button class="btn sm" data-move="stop" title="停下">■</button>
            <button class="btn sm" data-move="right" title="向右">▶</button>
            <button class="btn sm" data-move="down" title="向下">▼</button>
          </div>
        </div>` : ""}
        </div>
        ${caps.tracking ? `<label class="sw"><input type="checkbox" id="ptzTrack"><span>移动追踪</span></label>` : ""}
        <div class="row">
          ${caps.calibrate ? `<button class="btn sm" id="ptzCal">云台校准</button>` : ""}
        </div>
        <div class="dim" id="ptzMsg"></div>
      </div>`,
      footer: `<button class="btn" id="ptzClose">关闭</button>`,
    });
    const msg = m.body.querySelector("#ptzMsg");
    const say = (t, kind = "") => { msg.textContent = t; msg.className = "dim " + kind; };
    const send = async (body, okText) => {
      say("执行中…");
      try {
        await api("/api/ptz/" + encodeURIComponent(l.id), { method: "POST", body });
        say(okText, "ok");
      } catch (e) {
        say("失败：" + e.message, "err");
      }
    };
    m.body.querySelectorAll("[data-preset]").forEach((b) => {
      b.onclick = () => {
        m.body.querySelectorAll("[data-preset]").forEach((x) => x.classList.toggle("on", x === b));
        send({ op: "preset", value: Number(b.dataset.preset) }, `已切到${b.dataset.preset === "0" ? "原位" : "位置 " + b.dataset.preset}`);
      };
    });
        const DIR_CN = { left: "左", right: "右", up: "上", down: "下" };
    const step = (dir) => {
      if (dir === "stop") return send({ op: "move", direction: "stop" }, "已停下");
      send({ op: "move", direction: dir, ms: 400 }, `已向${DIR_CN[dir]}转一步`);
    };
    m.body.querySelectorAll("[data-move]").forEach((b) => {
      b.onclick = () => step(b.dataset.move);
    });
    // Arrow keys are the whole point of a step control: tapping a button with a
    // mouse is slower than holding a key while watching the picture.
    const onKey = (e) => {
      if (!document.body.contains(m.body)) {
        document.removeEventListener("keydown", onKey);
        return;
      }
      const dir = { ArrowLeft: "left", ArrowRight: "right", ArrowUp: "up", ArrowDown: "down" }[e.key];
      if (!dir) return;
      if (e.target && /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName)) return;
      e.preventDefault();
      step(dir);
    };
    if (caps.move) document.addEventListener("keydown", onKey);
const track = m.body.querySelector("#ptzTrack");
    if (track) track.onchange = () => send({ op: "tracking", on: track.checked }, track.checked ? "已开启移动追踪" : "已关闭移动追踪");
    const cal = m.body.querySelector("#ptzCal");
    if (cal) cal.onclick = () => send({ op: "calibrate" }, "校准指令已下发，云台会自动回中");
    m.foot.querySelector("#ptzClose").onclick = m.close;
  }

  // A camera that only exists in the account is reached through the cloud relay.
  // That path works, it is just slower to come up, so the tile tries it and only
  // explains itself if the picture really does not arrive.
  function awayCamera(cam) {
    return !!cam && cam.source !== "rtsp" && !cam.host;
  }

  function tileHTML(l, i) {
    const st = liveStats(l.cam.id);
    return `<div class="tile${mode === "carousel" && !solo ? (i === active ? " on" : "") : ""}" data-lens="${esc(l.id)}" data-i="${i}">
      <div class="stage">
        <div class="overlay-top">
          <span class="name">${esc(l.name)}</span>
          <span class="badge" data-role="state">连接中</span>
          <span class="badge" data-role="stats"></span>
        </div>
        <div class="status"><span data-role="res"></span></div>
        <div class="ctl">
          <button class="btn sm" data-act="snap" title="抓拍当前画面">抓拍</button>
          <button class="btn sm hide" data-act="ptz" title="云台预置位与校准">云台</button>
          <button class="btn sm" data-act="rtc" title="WebRTC 低延迟（约 0.3 秒，H.264）">低延迟</button>
          <button class="btn sm" data-act="fs" title="全屏">全屏</button>
          ${solo ? `<button class="btn sm" data-act="grid">返回宫格</button>` : `<button class="btn sm" data-act="solo">单画面</button>`}
        </div>
        <div class="offline hide" data-role="offline"><div class="spinner"></div><div>正在连接画面…</div></div>
        <div class="idle hide" data-role="idle"><div>轮播等待中</div></div>
        <div class="away hide" data-role="away">
          <div class="away-t">这台相机在别的网络</div>
          <div class="away-d">它在云端注册，本机没有它的局域网地址。服务端会走云端中继取流，第一次连上要十几秒；一直停在这里说明中继没建起来，看看相机是不是离线。</div>
        </div>
      </div>
    </div>`;
  }

  // WebRTC hands the tile to a peer connection for sub-second latency. It is a
  // per-tile choice, not the default: MSE survives bad networks better and
  // keeps working on browsers without WebRTC. A peer connection cannot be parked
  // off-screen the way a MediaSource can, so this mode ends when the page does.
  let rtcPC = null;
  async function startWebRTC(l, video, node) {
    if (!window.RTCPeerConnection) { toast("这个浏览器不支持 WebRTC", "warn"); return; }
    const btn = node.querySelector('[data-act="rtc"]');
    const badge = node.querySelector('[data-role="state"]');
    const offline = node.querySelector('[data-role="offline"]');
    btn.disabled = true;
    badge.className = "badge warn dot";
    badge.textContent = "低延迟协商中";
    let pc = null;
    try {
      pc = new RTCPeerConnection({ iceServers: [] });
      rtcPC = pc;
      // Kept on window so a diagnostic (or the UI test) can read getStats:
      // whether sound really arrives is only visible in inbound-rtp counters.
      window.__kanjiaRTC = pc;
      pc.addTransceiver("video", { direction: "recvonly" });
      // The server sends a second Opus track. Asking for it here is what puts
      // an audio m-line in the offer; without it the answer has nowhere to put
      // the sound. Lenses without a microphone simply never send packets.
      pc.addTransceiver("audio", { direction: "recvonly" });
      const remote = new MediaStream();
      pc.ontrack = (e) => {
        // Two tracks arrive on two different streams; keep one MediaStream and
        // add to it, or the second track would replace the picture.
        remote.addTrack(e.track);
        video.srcObject = remote;
        video.play().catch(() => {});
      };
      pc.onconnectionstatechange = () => {
        if (pc.connectionState === "failed" || pc.connectionState === "disconnected") {
          toast("WebRTC 断开了，回到默认直播", "warn");
          try { pc.close(); } catch (_) {}
          if (rtcPC === pc) rtcPC = null;
          rtcSet.delete(l.id);
          mountTiles();
        }
      };
      await pc.setLocalDescription(await pc.createOffer());
      await new Promise((res) => {
        if (pc.iceGatheringState === "complete") return res();
        pc.addEventListener("icegatheringstatechange", () => {
          if (pc.iceGatheringState === "complete") res();
        });
        setTimeout(res, 2500);
      });
      const res = await fetch(`/api/webrtc/${encodeURIComponent(l.id)}`, {
        method: "POST",
        headers: { "Content-Type": "application/sdp", Authorization: "Bearer " + token() },
        body: pc.localDescription.sdp,
      });
      if (!res.ok) {
        let msg = "";
        try { msg = (await res.json()).error || ""; } catch (_) { msg = await res.text(); }
        throw new Error(msg || `HTTP ${res.status}`);
      }
      const answer = await res.text();
      // One decoder at a time; both playing would fight for the network.
      const held = entries.get(l.id);
      if (held) { pool.stopOne(held.entry.key); entries.delete(l.id); }
      rtcSet.add(l.id);
      await pc.setRemoteDescription({ type: "answer", sdp: answer });
      badge.className = "badge ok dot";
      badge.textContent = "低延迟";
      offline.classList.add("hide");
      video.addEventListener("playing", () => {
        badge.className = "badge ok dot";
        badge.textContent = "低延迟";
        offline.classList.add("hide");
      }, { once: true });
    } catch (e) {
      if (pc) { try { pc.close(); } catch (_) {} }
      if (rtcPC === pc) rtcPC = null;
      badge.className = "badge";
      badge.textContent = "连接中";
      toast("WebRTC 没连上：" + e.message, "err", 4000);
      mountTiles();
    } finally {
      btn.disabled = false;
    }
  }

  function releaseAll() {
    for (const { entry, onState } of entries.values()) pool.release(entry, onState);
    entries.clear();
  }

  function attachStream(l, node, i) {
    const stage = node.querySelector(".stage");
    const stateBadge = node.querySelector('[data-role="state"]');
    const offline = node.querySelector('[data-role="offline"]');
    const idle = node.querySelector('[data-role="idle"]');
    const entry = pool.acquire({ lens: l.id, ...streamOpts() });
    const onState = (state) => {
      if (quality === "auto") {
        autoHeight = (entry.player && entry.player.height) || autoHeight;
        codecBadge.textContent = badgeText();
      }
      // 状态文字交给 paintBadge：它看的是 <video> 的解码状态，而不是 HTTP 响应。
      paintBadge({ stateBadge, offline }, { entry });
    };
    pool.attach(entry, stage, onState);
    entry.video.muted = muted;
    entries.set(l.id, { entry, onState });

    const away = node.querySelector('[data-role="away"]');
    if (away && awayCamera(l.cam)) {
      // The relay needs a while: give it 15 seconds before saying anything.
      const hint = setTimeout(() => {
        if (entry.video.readyState < 2) away.classList.remove("hide");
      }, 15000);
      entry.video.addEventListener("playing", () => {
        clearTimeout(hint);
        away.classList.add("hide");
      }, { once: true });
    }

    entry.video.addEventListener("playing", () => {
      paintBadge({ stateBadge, offline }, { entry });
      idle.classList.add("hide");
    }, { once: true });
    node._lensIndex = i;
    return entry;
  }

  function syncStreams() {
    const list = tilesFor();
    let streaming = 0;
    for (const [i, l] of list.entries()) {
      const have = entries.get(l.id);
      const want = shouldStream(l, i) && streaming < MEDIA_BUDGET;
      if (want) streaming++;
      if (want && !have) {
        const node = grid.querySelector(`[data-lens="${cssEscape(l.id)}"]`);
        if (node) attachStream(l, node, i);
      } else if (!want && have) {
        pool.stopOne(have.entry.key);
        entries.delete(l.id);
        const node = grid.querySelector(`[data-lens="${cssEscape(l.id)}"]`);
        const idle = node && node.querySelector('[data-role="idle"]');
        if (idle) {
          idle.classList.remove("hide");
          idle.textContent = "等待资源";
          idle.title = `同一时间最多看 ${MEDIA_BUDGET} 路，这一路要等前面的镜头让出连接`;
        }
      }
    }
  }

  function setActive(i, { manual = false } = {}) {
    active = i;
    if (mode !== "carousel" || solo) return;
    grid.querySelectorAll(".tile").forEach((n) => {
      n.classList.toggle("on", Number(n.dataset.i) === i);
    });
    renderDots(dots, lenses.length, i, (k) => { carousel && carousel.jump(k); });
    syncStreams();
    if (manual && carousel) carousel.pause();
  }


  // Selection is the wall's real input: every enabled lens can be watched,
  // recording or not (KJ-UI-R19-001). Grouped by camera so a dual-lens device
  // reads as one device with two selectable lenses.
  function openPicker() {
    const groups = new Map();
    for (const l of lenses) {
      if (!groups.has(l.cam.id)) groups.set(l.cam.id, { cam: l.cam, items: [] });
      groups.get(l.cam.id).items.push(l);
    }
    const recCount = (l) => !!(l.lens && l.lens.record);
    const rows = [...groups.values()].map(({ cam, items }) => `
      <div class="pick-group">
        <div class="pick-cam">${esc(cam.name)}<span class="dim"> · ${items.length} 镜头</span></div>
        ${items.map((l) => `
          <label class="pick-row">
            <input type="checkbox" data-pick="${esc(l.id)}" ${sel.includes(l.id) ? "checked" : ""}>
            <span class="pick-name">${esc(l.name)}</span>
            <span class="badge ${recCount(l) ? "ok" : ""}">${recCount(l) ? "录像中" : "仅实时"}</span>
          </label>`).join("")}
      </div>`).join("");
    const m = modal({
      title: "选择镜头",
      wide: true,
      html: `<p class="sub">勾选要在实时墙上看的所有镜头。没开录像的镜头也能看，只是不会因此开始录像。</p>
        <div class="pick-tools">
          <label class="chk"><input type="checkbox" id="pickOnlyRec"> 只看正在录像</label>
          <span class="grow"></span>
          <button class="btn sm ghost" id="pickAll">全选</button>
          <button class="btn sm ghost" id="pickNone">清空</button>
        </div>
        <div class="pick-list" id="pickList">${rows}</div>`,
      footer: `<span class="dim" id="pickCount"></span><span class="grow"></span>
        <button class="btn ghost" data-close>取消</button>
        <button class="btn" id="pickApply">应用</button>`,
    });
    const list = m.body.querySelector("#pickList");
    const onlyRec = m.body.querySelector("#pickOnlyRec");
    const count = m.foot.querySelector("#pickCount");
    const boxes = () => [...list.querySelectorAll("input[data-pick]")];
    const refresh = () => {
      const n = boxes().filter((b) => b.checked).length;
      count.textContent = `已选 ${n} 路`;
      m.foot.querySelector("#pickApply").disabled = n === 0;
    };
    onlyRec.onchange = () => {
      for (const b of boxes()) {
        const lens = byID.get(b.dataset.pick);
        const row = b.closest(".pick-row");
        const hide = onlyRec.checked && !(lens && lens.lens && lens.lens.record);
        row.classList.toggle("hide", hide);
        if (hide) b.checked = false;
      }
      refresh();
    };
    m.body.querySelector("#pickAll").onclick = () => {
      for (const b of boxes()) {
        if (!b.closest(".pick-row").classList.contains("hide")) b.checked = true;
      }
      refresh();
    };
    m.body.querySelector("#pickNone").onclick = () => { for (const b of boxes()) b.checked = false; refresh(); };
    list.onchange = refresh;
    m.foot.querySelector("#pickApply").onclick = () => {
      const next = boxes().filter((b) => b.checked).map((b) => b.dataset.pick);
      sel = next.length ? next : sel;
      localStorage.setItem("kanjia_live_sel", JSON.stringify(sel));
      page = 0;
      localStorage.setItem("kanjia_live_page", "0");
      solo = "";
      m.close();
      mountTiles();
    };
    refresh();
  }
  root.querySelector("#lvPick").onclick = openPicker;

  function mountTiles() {
    if (rtcPC) { try { rtcPC.close(); } catch (_) {} rtcPC = null; }
    const list = tilesFor();
    // A tile that left the page stops streaming. Round 19 kept every acquired
    // stream alive in the keeper host, so six selected lenses held six HTTP
    // connections even in single view and the page could not call its own API
    // (KJ-UI-R19-002). Background playback stays an explicit choice, not a side
    // effect of having visited the page.
    const keep = new Set(list.map((l) => l.id));
    for (const [id, rec] of entries) {
      if (!keep.has(id)) {
        pool.stopOne(rec.entry.key);
        entries.delete(id);
      }
    }
    releaseAll();
    grid.className = "grid-live n" + (solo ? 1 : capNow()) + (mode === "carousel" && !solo ? " carousel" : "");
    grid.innerHTML = list.map((l, i) => tileHTML(l, i)).join("");
    tiles.clear();
    const totalPages = pages();
    const pager = root.querySelector("#lvPager");
    pager.classList.toggle("hide", !!solo || totalPages < 2);
    root.querySelector("#lvPageText").textContent = `第 ${page + 1}/${totalPages} 页`;
    root.querySelector("#lvCount").textContent = solo
      ? "单画面"
      : `${sel.length} 路已选 · 本页 ${list.length} 路`;

    for (const [i, l] of list.entries()) {
      const node = grid.querySelector(`[data-lens="${cssEscape(l.id)}"]`);
      if (!node) continue;
      const stateBadge = node.querySelector('[data-role="state"]');
      const statsBadge = node.querySelector('[data-role="stats"]');
      const resEl = node.querySelector('[data-role="res"]');
      const offline = node.querySelector('[data-role="offline"]');
      const away = node.querySelector('[data-role="away"]');
      tiles.set(l.id, { node, stateBadge, statsBadge, resEl, offline, away, camID: l.cam.id });

      node.querySelector('[data-act="snap"]').onclick = () => {
        const v = node.querySelector(".stage video");
        if (!v || !snapshot(v, `${l.cam.name}-${Date.now()}.png`)) toast("画面还没准备好", "warn");
      };
      node.querySelector('[data-act="fs"]').onclick = () => {
        const st = node.querySelector(".stage");
        if (document.fullscreenElement) document.exitFullscreen();
        else st.requestFullscreen?.().catch(() => {});
      };
      const soloBtn = node.querySelector('[data-act="solo"]');
      if (soloBtn) soloBtn.onclick = () => { solo = l.id; mountTiles(); };
      const gridBtn = node.querySelector('[data-act="grid"]');
      if (gridBtn) gridBtn.onclick = () => { solo = ""; mountTiles(); };
      node.querySelector('[data-act="rtc"]').onclick = () => {
        const v = node.querySelector(".stage video");
        if (v) startWebRTC(l, v, node);
        else toast("画面还没准备好", "warn");
      };
      setupPTZ(node.querySelector('[data-act="ptz"]'), l);
    }

    syncStreams();
    if (mode === "carousel" && !solo) {
      if (!carousel) carousel = makeCarousel();
      renderDots(dots, lenses.length, active, (k) => { carousel && carousel.jump(k); });
      carousel.start();
    } else if (carousel) {
      carousel.stop();
    }
    root.querySelector("#lvLayout").value = layoutMode;
    root.querySelectorAll("#lvMonMode button").forEach((b) => b.classList.toggle("on", b.dataset.m === mode));
  }

  function makeCarousel() {
    return createCarousel({
      count: lenses.length,
      sec: carouselSec,
      onChange: (i) => setActive(i),
      prewarm: (i) => {
        const l = lenses[i];
        if (!l || rtcSet.has(l.id) || entries.has(l.id)) return;
        const node = grid.querySelector(`[data-lens="${cssEscape(l.id)}"]`);
        if (node) attachStream(l, node, i);
      },
    });
  }

  // stats refresh
  // 收到 HTTP 响应不等于看到画面。播放器一拿到响应就报 "live"，于是 0×0 的
  // <video> 也能顶着绿色「直播」（Round 13 生产截图 KJ-UI-R13-006）。徽标一律
  // 按解码状态判定，并区分「已收到数据但还没解码」。
  //
  // 只看 videoWidth 还不够：切换镜头或换质量后，元素上还留着上一段的尺寸，
  // 于是绿色「直播」能顶在 0×0 的统计行上（Round 16 生产截图 KJ-R16-017）。
  // 现在要求「上一拍之后确实有新帧或 currentTime 前进」，画面停住就退回缓冲中。
  function frameMark(v) {
    let frames = 0;
    try {
      frames = v.getVideoPlaybackQuality ? v.getVideoPlaybackQuality().totalVideoFrames : 0;
    } catch { frames = 0; }
    return { frames, ct: v.currentTime || 0, w: v.videoWidth || 0, h: v.videoHeight || 0 };
  }

  function paintBadge(t, held) {
    if (!t || !held) return;
    const v = held.entry.video;
    const player = held.entry.player;
    const bytes = (player && player.bytes) || 0;
    const state = player && player.state;
    const now = frameMark(v);
    const prev = held.mark;
    held.mark = now;
    const progressed = !!prev && (now.frames > prev.frames || now.ct > prev.ct + 0.05);
    const w = now.w;
    let text = "连接中", cls = "badge";
    if (state === "reconnecting") {
      text = "重连中"; cls = "badge warn dot";
    } else if (w > 0 && v.readyState >= 3 && progressed) {
      text = "直播"; cls = "badge ok dot";
    } else if (w > 0) {
      text = "缓冲中"; cls = "badge warn dot";
    } else if (bytes > 0) {
      text = "已收到数据，等待解码"; cls = "badge warn dot";
    }
    if (t.stateBadge.textContent !== text) {
      t.stateBadge.className = cls;
      t.stateBadge.textContent = text;
    }
    t.offline.classList.toggle("hide", state !== "reconnecting");
  }

  const statsTimer = setInterval(() => {
    for (const [id, t] of tiles) {
      const held = entries.get(id);
      if (!held) continue;
      const s = held.entry.player.stats();
      const kb = held.entry.player.bytes / 1024;
      // 统计行与徽标读同一份事实：优先元素实测尺寸，播放器统计只作补充。
      const vw = (held.entry.video && held.entry.video.videoWidth) || 0;
      const vh = (held.entry.video && held.entry.video.videoHeight) || 0;
      // KJ-UI-R17-002: these numbers are level-three information. They are what
      // proves a picture is really decoding, so they must stay reachable — but
      // showing them under every tile made the default page read like a debug
      // build. They appear only while 诊断 is on.
      t.resEl.textContent = !diag ? "" : held.entry.player.bytes > 0
        ? `${vw || s.width || 0}×${vh || s.height || 0} · ${(kb / 1024).toFixed(1)} MB 已接收`
        : "尚未收到数据";
      paintBadge(t, held);
      const st = liveStats(t.camID);
      t.statsBadge.textContent = diag && st && st.subs ? `订阅 ${st.subs} · 丢帧 ${st.drops}` : "";
    }
  }, 2000);

  root.querySelector("#lvLayout").onchange = (e) => {
    layoutMode = e.target.value;
    page = 0;
    solo = "";
    mode = "grid";
    localStorage.setItem("kanjia_live_layout", layoutMode);
    localStorage.setItem("kanjia_live_page", "0");
    localStorage.setItem("kanjia_live_mode", "grid");
    mountTiles();
  };
  root.querySelector("#lvPager").onclick = (e) => {
    const b = e.target.closest("button[data-pg]");
    if (!b) return;
    page = Math.max(0, Math.min(pages() - 1, page + Number(b.dataset.pg)));
    localStorage.setItem("kanjia_live_page", String(page));
    mountTiles();
  };
  root.querySelector("#lvMute").onclick = (e) => {
    muted = !muted;
    localStorage.setItem("kanjia_live_muted", muted ? "1" : "0");
    e.currentTarget.innerHTML = icon("volume") + (muted ? "全部静音" : "全部有声");
    for (const { entry } of entries.values()) entry.video.muted = muted;
  };
  root.querySelector("#lvReload").onclick = () => {
    for (const { entry } of entries.values()) pool.stopOne(entry.key);
    entries.clear();
    mountTiles();
  };
  // KJ-UI-R17-002: the diagnostic numbers are useful but were permanent; the
  // default tile now shows only the name and the state badge.
  const diagBtn = root.querySelector("#lvDiag");
  const applyDiag = () => {
    diagBtn.setAttribute("aria-pressed", diag ? "true" : "false");
    diagBtn.classList.toggle("on", diag);
    root.classList.toggle("live-diag", diag);
    for (const t of tiles.values()) {
      if (!diag) { t.resEl.textContent = ""; t.statsBadge.textContent = ""; }
    }
  };
  diagBtn.onclick = () => {
    diag = !diag;
    localStorage.setItem("kanjia_live_diag", diag ? "1" : "0");
    applyDiag();
  };
  applyDiag();

  function enterMonitor(m) {
    monitoring = true;
    mode = m;
    localStorage.setItem("kanjia_live_mode", m);
    if (m === "grid" && layoutMode === "auto") layoutMode = "4";
    root.classList.add("monitor");
    monBar.classList.remove("hide");
    mountTiles();
    const el = root;
    if (el.requestFullscreen) el.requestFullscreen().catch(() => {});
  }

  function exitMonitor() {
    monitoring = false;
    root.classList.remove("monitor");
    monBar.classList.add("hide");
    if (carousel) { carousel.stop(); carousel = null; }
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    mode = "grid";
    mountTiles();
  }

  root.querySelector("#lvMonitor").onclick = () => enterMonitor(mode === "carousel" ? "carousel" : "grid");
  root.querySelector("#lvMonExit").onclick = exitMonitor;
  root.querySelector("#lvMonMode").onclick = (e) => {
    const b = e.target.closest("button[data-m]");
    if (!b || b.dataset.m === mode) return;
    mode = b.dataset.m;
    localStorage.setItem("kanjia_live_mode", mode);
    if (carousel) { carousel.stop(); carousel = null; }
    mountTiles();
  };
  root.querySelector("#lvMonSec").onchange = (e) => {
    carouselSec = clampSec(e.target.value);
    localStorage.setItem("kanjia_live_carousel_sec", String(carouselSec));
    if (carousel) carousel.setSec(carouselSec);
  };
  const onFsChange = () => {
    if (monitoring && !document.fullscreenElement) exitMonitor();
  };
  document.addEventListener("fullscreenchange", onFsChange);

  const onKey = (e) => {
    if (e.target.matches("input,select,textarea")) return;
    // Escape is the only way out on a keyboard, and requestFullscreen is not
    // guaranteed: without this, a browser that refused full screen would trap the
    // operator in a fixed overlay with no exit.
    if (monitoring && e.key === "Escape") { exitMonitor(); return; }
    if (monitoring && mode === "carousel" && carousel) {
      if (e.key === "ArrowRight") { carousel.next(); return; }
      if (e.key === "ArrowLeft") { carousel.prev(); return; }
    }
    const list = tilesFor();
    const n = Number(e.key);
    if (n >= 1 && n <= list.length) {
      solo = list[n - 1].id;
      mountTiles();
    } else if (e.key === "Escape" && solo) {
      solo = "";
      mountTiles();
    } else if (e.key.toLowerCase() === "m") {
      root.querySelector("#lvMute").click();
    }
  };
  // The tab going to the background must not tear anything down: the pooled
  // streams keep buffering, and trim() drops the backlog when they come back.
  const onVis = () => {
    for (const { entry } of entries.values()) {
      if (document.hidden) continue;
      entry.video.play().catch(() => {});
    }
  };
  document.addEventListener("keydown", onKey);
  document.addEventListener("visibilitychange", onVis);
  if (mode === "carousel" && !solo) {
    // Opening the page with carousel as the remembered mode should not require a
    // second click.
    monBar.classList.remove("hide");
  }

  mountTiles();
  pauseOnHover(grid, { pause() { if (carousel) carousel.pause(); }, resume() { if (carousel) carousel.resume(); } });

  return () => {
    clearInterval(statsTimer);
    document.removeEventListener("keydown", onKey);
    document.removeEventListener("visibilitychange", onVis);
    document.removeEventListener("fullscreenchange", onFsChange);
    if (carousel) { carousel.stop(); carousel = null; }
    if (rtcPC) { try { rtcPC.close(); } catch (_) {} rtcPC = null; }
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    // Hand the streams back to the pool instead of stopping them: the operator
    // is very likely to come back, and re-negotiating four streams takes seconds.
    releaseAll();
  };
}

function clampSec(v) {
  const n = Number(v);
  return [8, 12, 20, 30].includes(n) ? n : 12;
}

function cssEscape(s) {
  return String(s).replace(/["\\]/g, "\\$&");
}
