// views/live.js — multi-camera live wall with per-tile stream control.

import { S, lensList, liveStats } from "../store.js";
import { esc } from "../util.js";
import { modal, toast, icon } from "../ui.js";
import { api, token } from "../api.js";
import { LivePlayer, snapshot, supportsHEVC } from "../player.js";

export function render(root, query = {}) {
  const lenses = lensList();
  if (!lenses.length) {
    root.innerHTML = `<div class="empty">还没有相机，先去「相机」页添加一台。</div>`;
    return;
  }

  let solo = query.lens && lenses.find((l) => l.id === query.lens) ? query.lens : "";
  let layout = solo ? 1 : Number(localStorage.getItem("kanjia_live_layout") || 0) || Math.min(4, Math.max(1, lenses.length));
  if (![1, 2, 4].includes(layout)) layout = 4;
  let muted = localStorage.getItem("kanjia_live_muted") !== "0";

  const players = new Map(); // lensID -> LivePlayer
  const tiles = new Map();   // lensID -> {nodes}

  root.innerHTML = `
    <div class="page-head">
      <div><h2>实时</h2><p class="sub">低延迟 fMP4 直播；单画面看细节，宫格看全局。键盘 1–9 选镜头，Esc 回宫格。</p></div>
      <div class="page-actions">
        <span class="badge" id="lvCodec"></span>
        <span class="badge" id="lvCount"></span>
      </div>
    </div>
    <div class="toolbar">
      <div class="seg" id="lvLayout" role="group" aria-label="布局">
        ${[1, 2, 4].map((n) => `<button data-n="${n}" class="${n === layout ? "on" : ""}">${n === 1 ? "单画面" : n === 2 ? "2 宫格" : "4 宫格"}</button>`).join("")}
      </div>
      <button class="btn ghost sm" id="lvMute">${icon("volume")}${muted ? "全部静音" : "全部有声"}</button>
      <button class="btn ghost sm" id="lvReload">${icon("refresh")}重新连接</button>
      <span class="grow"></span>
      <label class="toolbar-field"><span>画质</span>
        <select id="lvQuality">
          <option value="720">720p 转码（省流）</option>
          <option value="480">480p 转码</option>
          <option value="hevc">原画 HEVC 直通</option>
        </select>
      </label>
    </div>
    <div class="grid-live" id="lvGrid"></div>`;

  const grid = root.querySelector("#lvGrid");
  const codecBadge = root.querySelector("#lvCodec");
  const qualitySel = root.querySelector("#lvQuality");
  // Default comes from the server config so a fresh browser matches what the
  // daemon sends; an explicit choice in this browser always wins.
  const cfgCodec = (S.cfg && S.cfg.live_codec) === "hevc" ? "hevc" : "h264";
  const cfgHeight = (S.cfg && S.cfg.live_height) || 720;
  let quality = localStorage.getItem("kanjia_live_quality") || (cfgCodec === "hevc" ? "hevc" : String(cfgHeight));
  if (![...qualitySel.options].some((o) => o.value === quality)) quality = "720";
  qualitySel.value = quality;
  codecBadge.textContent = quality === "hevc" ? "原画 HEVC" : quality + "p 转码";
  qualitySel.onchange = () => {
    quality = qualitySel.value;
    localStorage.setItem("kanjia_live_quality", quality);
    codecBadge.textContent = quality === "hevc" ? "原画 HEVC" : quality + "p 转码";
    for (const p of players.values()) p.stop();
    players.clear();
    tiles.clear();
    grid.innerHTML = "";
    mountTiles();
  };

  function visibleLenses() {
    if (solo) return lenses.filter((l) => l.id === solo);
    return lenses.slice(0, layout);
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
    const track = m.body.querySelector("#ptzTrack");
    if (track) track.onchange = () => send({ op: "tracking", on: track.checked }, track.checked ? "已开启移动追踪" : "已关闭移动追踪");
    const cal = m.body.querySelector("#ptzCal");
    if (cal) cal.onclick = () => send({ op: "calibrate" }, "校准指令已下发，云台会自动回中");
    m.foot.querySelector("#ptzClose").onclick = m.close;
  }

  // A MIoT camera with no LAN address is registered on the account but lives on
// another network. The cloud will not hand out a relay, so the tile must say
// so instead of spinning forever.
function awayCamera(cam) {
  return !!cam && cam.source !== "rtsp" && !cam.host;
}

function tileHTML(l) {    const st = liveStats(l.cam.id);
    return `<div class="tile" data-lens="${esc(l.id)}">
      <div class="stage">
        <video muted playsinline autoplay preload="none"></video>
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
        <div class="away hide" data-role="away">
          <div class="away-t">这台相机在别的网络</div>
          <div class="away-d">云端没有给出它的局域网地址，本机取不到码流。把那个网段接到本机（VPN / 子网路由），或在这个站点换一台支持 RTSP 的相机。</div>
        </div>
      </div>
    </div>`;
  }

  // WebRTC hands the tile to a peer connection for sub-second latency. It is a
  // per-tile choice, not the default: MSE survives bad networks better and
  // keeps working on browsers without WebRTC.
  let rtcPC = null;
  async function startWebRTC(l, video, node, mse) {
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
      pc.addTransceiver("video", { direction: "recvonly" });
      pc.ontrack = (e) => {
        video.srcObject = e.streams[0] || new MediaStream([e.track]);
        video.play().catch(() => {});
      };
      pc.onconnectionstatechange = () => {
        if (pc.connectionState === "failed" || pc.connectionState === "disconnected") {
          toast("WebRTC 断开了，回到默认直播", "warn");
          try { pc.close(); } catch (_) {}
          if (rtcPC === pc) rtcPC = null;
          mse.start();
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
      mse.stop(); // one decoder at a time; both playing would fight for the network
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
      mse.start();
      badge.className = "badge";
      badge.textContent = "连接中";
      toast("WebRTC 没连上：" + e.message, "err", 4000);
    } finally {
      btn.disabled = false;
    }
  }

  function mountTiles() {
    if (rtcPC) { try { rtcPC.close(); } catch (_) {} rtcPC = null; }
    // stop players that are no longer visible
    const keep = new Set(visibleLenses().map((l) => l.id));
    for (const [id, p] of players) if (!keep.has(id)) { p.stop(); players.delete(id); }

    grid.className = "grid-live n" + (solo ? 1 : layout);
    grid.innerHTML = visibleLenses().map(tileHTML).join("");
    tiles.clear();

    for (const l of visibleLenses()) {
      const node = grid.querySelector(`[data-lens="${cssEscape(l.id)}"]`);
      if (!node) continue;
      const video = node.querySelector("video");
      const stateBadge = node.querySelector('[data-role="state"]');
      const statsBadge = node.querySelector('[data-role="stats"]');
      const resEl = node.querySelector('[data-role="res"]');
      const offline = node.querySelector('[data-role="offline"]');
      const away = node.querySelector('[data-role="away"]');
      tiles.set(l.id, { node, video, stateBadge, statsBadge, resEl, offline, away, camID: l.cam.id });

      if (awayCamera(l.cam)) {
        stateBadge.className = "badge warn dot";
        stateBadge.textContent = "异地";
        offline.classList.add("hide");
        away.classList.remove("hide");
        // Nothing on this tile can work without a stream; leave fullscreen on.
        for (const b of node.querySelectorAll("[data-act]")) if (b.dataset.act !== "fs") b.disabled = true;
        continue;
      }

      const p = new LivePlayer(video, {
        lens: l.id,
        codec: quality === "hevc" ? "hevc" : "h264",
        height: quality === "hevc" ? 0 : Number(quality) || 720,
        onState: (state) => {
          if (state === "live") {
            stateBadge.className = "badge ok dot";
            stateBadge.textContent = "直播";
            offline.classList.add("hide");
          } else if (state === "reconnecting") {
            stateBadge.className = "badge warn dot";
            stateBadge.textContent = "重连中";
            offline.classList.remove("hide");
          } else {
            stateBadge.className = "badge";
            stateBadge.textContent = "连接中";
            offline.classList.remove("hide");
          }
        },
      });
      video.addEventListener("playing", () => {
        stateBadge.className = "badge ok dot";
        stateBadge.textContent = "直播";
        offline.classList.add("hide");
      });
      players.set(l.id, p);
      video.muted = muted;
      p.start();

      node.querySelector('[data-act="snap"]').onclick = () => {
        if (!snapshot(video, `${l.cam.name}-${Date.now()}.png`)) toast("画面还没准备好", "warn");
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
        startWebRTC(l, video, node, p);
      };
      setupPTZ(node.querySelector('[data-act="ptz"]'), l);
    }

    root.querySelector("#lvCount").textContent = `${visibleLenses().length}/${lenses.length} 路`;
    // ensure exactly one playing element per tile and re-layout safely
    root.querySelectorAll("#lvLayout button").forEach((b) => b.classList.toggle("on", Number(b.dataset.n) === layout));
  }

  // stats refresh
  const statsTimer = setInterval(() => {
    for (const [id, t] of tiles) {
      const p = players.get(id);
      if (!p) continue;
      const s = p.stats();
      const kb = p.bytes / 1024;
      t.resEl.textContent = `${s.width || 0}×${s.height || 0} · ${(kb / 1024).toFixed(1)} MB 已接收`;
      const st = liveStats(t.camID);
      t.statsBadge.textContent = st && st.subs ? `订阅 ${st.subs} · 丢帧 ${st.drops}` : "";
    }
  }, 2000);

  root.querySelector("#lvLayout").onclick = (e) => {
    const b = e.target.closest("button[data-n]");
    if (!b) return;
    layout = Number(b.dataset.n);
    solo = "";
    localStorage.setItem("kanjia_live_layout", String(layout));
    mountTiles();
  };
  root.querySelector("#lvMute").onclick = (e) => {
    muted = !muted;
    localStorage.setItem("kanjia_live_muted", muted ? "1" : "0");
    e.currentTarget.textContent = muted ? "全部静音" : "全部有声";
    for (const [, t] of tiles) t.video.muted = muted;
  };
  root.querySelector("#lvReload").onclick = () => {
    for (const [, p] of players) p.stop();
    players.clear();
    mountTiles();
  };

  const onKey = (e) => {
    if (e.target.matches("input,select,textarea")) return;
    const list = visibleLenses();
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
  const onVis = () => {
    for (const [, p] of players) {
      if (document.hidden) p.pause();
      else p.resume();
    }
  };
  document.addEventListener("keydown", onKey);
  document.addEventListener("visibilitychange", onVis);

  mountTiles();

  return () => {
    clearInterval(statsTimer);
    document.removeEventListener("keydown", onKey);
    document.removeEventListener("visibilitychange", onVis);
    for (const [, p] of players) p.stop();
    players.clear();
  };
}

function cssEscape(s) {
  return String(s).replace(/["\\]/g, "\\$&");
}
