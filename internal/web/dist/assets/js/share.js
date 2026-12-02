// Standalone share viewer. Everything here is intentionally self-contained: the
// page is opened by people who have no session, so it cannot import the admin
// modules (they all assume a bearer token in localStorage).

const token = location.pathname.replace(/\/+$/, "").split("/").pop() || "";
const base = "/api/share/" + encodeURIComponent(token);

const $ = (id) => document.getElementById(id);
const grid = $("shGrid");
const clockEl = $("shClock");
const liveBadge = $("shLive");

// The server picks the encoder at runtime (VAAPI or libx264), so the profile in
// the SPS can be high@5.0 or main@5.0. Offer both and let MediaSource decide;
// a wrong codec string makes addSourceBuffer throw and the tile never plays.
const MIMES = [
  'video/mp4; codecs="avc1.640032"',
  'video/mp4; codecs="avc1.4D4032"',
  'video/mp4; codecs="avc1.42E01E"',
];
const pickMime = () => MIMES.find((m) => window.MediaSource && MediaSource.isTypeSupported(m)) || "";
const MIME = pickMime();
const muteState = { all: true };

function fmtClock(ms) {
  const d = new Date(ms);
  const p = (n) => String(n).padStart(2, "0");
  return p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
}

function ago(ms) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000));
  if (s < 60) return s + " 秒前";
  if (s < 3600) return Math.round(s / 60) + " 分钟前";
  return Math.round(s / 3600) + " 小时前";
}

const TYPE_CN = { person: "人", vehicle: "车", pet: "宠物", motion: "移动", object: "物体" };
const TYPE_COLOR = { person: "#f85149", vehicle: "#4493f8", pet: "#d29922", motion: "#a371f7", object: "#8b949e" };

class SharePlayer {
  constructor(video, lens) {
    this.video = video;
    this.lens = lens;
    this.url = base + "/live/" + encodeURIComponent(lens) + "?height=720";
    this.ms = null;
    this.buf = [];
    this.timer = null;
    this.stopped = false;
    this.failures = 0;
  }

  supported() {
    return !!MIME;
  }

  start() {
    if (!this.supported()) {
      this.video.src = this.url; // progressive fMP4 still plays in most engines
      this.video.play().catch(() => {});
      this.setState("直连模式");
      return;
    }
    this.ms = new MediaSource();
    this.video.src = URL.createObjectURL(this.ms);
    this.ms.addEventListener("sourceopen", () => this.pump(), { once: true });
    this.video.muted = muteState.all;
    this.video.play().catch(() => {});
    // A stream that never reaches readyState 2 (missing keyframe, dead session)
    // must not leave the tile spinning on "直播" forever.
    clearTimeout(this.wd);
    this.wd = setTimeout(() => {
      if (this.running && this.video.readyState < 2) this.retry();
    }, 12000);
  }

  async pump() {
    try {
      this.sb = this.ms.addSourceBuffer(MIME);
    } catch (e) {
      console.warn("share: addSourceBuffer failed", MIME, String(e));
      this.setState("重连中");
      return this.retry();
    }
    try {
      const res = await fetch(this.url, { cache: "no-store" });
      if (!res.ok || !res.body) throw new Error("http " + res.status);
      this.running = true;
      this.setState("直播");
      const reader = res.body.getReader();
      let chunk = new Uint8Array(0);
      // The stream starts with ftyp+moov, then a run of moof/mdat. MSE needs the
      // init segment appended once before any media segment; dropping it (as the
      // first version did while hunting for "moof") leaves the element at
      // readyState 0 forever.
      let init = null;
      while (this.running) {
        const { value, done } = await reader.read();
        if (done) break;
        chunk = concat(chunk, value);
        if (!init) {
          const at = indexOf(chunk, 0x6d, 0x6f, 0x6f, 0x66);
          if (at > 0) {
            init = chunk.slice(0, at);
            chunk = chunk.slice(at);
          }
        }
        let idx;
        while ((idx = indexOf(chunk, 0x6d, 0x6f, 0x6f, 0x66)) >= 0) {
          const next = indexOfFrom(chunk, idx + 4, 0x6d, 0x6f, 0x6f, 0x66);
          if (next < 0) break;
          let seg = chunk.slice(idx, next);
          if (init) {
            seg = concat(init, seg);
            init = null;
          }
          this.push(seg);
          chunk = chunk.slice(next);
        }
        if (chunk.length > 8 << 20) chunk = chunk.slice(-4 << 20);
      }
      // The server gives up after ~6s without a keyframe and closes the body.
      // A clean EOF is not success: restart instead of leaving a black tile.
      if (this.running) this.retry();
    } catch (e) {
      if (!this.stopped) this.retry();
    }
  }

  push(seg) {
    if (!this.sb || this.sb.updating) {
      this.buf.push(seg);
      if (!this.flushing) this.flush();
      return;
    }
    this.append(seg);
  }

  flush() {
    if (!this.sb || this.sb.updating) return;
    const next = this.buf.shift();
    if (!next) {
      this.flushing = false;
      return;
    }
    this.flushing = true;
    this.append(next);
  }

  append(seg) {
    const buf = new Uint8Array(seg);
    try {
      this.sb.appendBuffer(buf);
      this.sb.addEventListener("updateend", () => {
        this.trim();
        this.flush();
      }, { once: true });
    } catch (e) {
      console.warn("share: appendBuffer failed", seg.length, String(e));
      this.flushing = false;
    }
  }

  trim() {
    const v = this.video;
    if (!this.sb || this.sb.updating) return;
    if (v.buffered.length && v.currentTime - v.buffered.start(0) > 20) {
      try {
        this.sb.remove(v.buffered.start(0), v.currentTime - 10);
      } catch (e) { /* keep playing */ }
    }
  }

  retry() {
    this.stop();
    if (this.stopped) return;
    this.failures++;
    this.setState(this.failures > 5 ? "离线" : "重连中");
    const wait = Math.min(8000, 1000 * this.failures);
    this.timer = setTimeout(() => this.start(), wait);
  }

  setState(text) {
    const el = this.video.parentElement.querySelector(".sh-state");
    if (el) {
      el.textContent = text;
      el.classList.toggle("ok", text === "直播");
    }
  }

  stop() {
    this.running = false;
    this.flushing = false;
    if (this.timer) clearTimeout(this.timer);
    if (this.wd) clearTimeout(this.wd);
    this.timer = null;
    this.wd = null;
    this.buf = [];
    try { this.video.pause(); } catch (e) { /* ignore */ }
  }
}

function concat(a, b) {
  const out = new Uint8Array(a.length + b.length);
  out.set(a, 0);
  out.set(b, a.length);
  return out;
}

function indexOf(buf, ...pat) {
  return indexOfFrom(buf, 0, ...pat);
}

// indexOfFrom finds a byte pattern starting at an offset. The old two-argument
// call site passed the offset as one more pattern byte, so the "next moof" probe
// could never match and no media segment was ever pushed.
function indexOfFrom(buf, from, ...pat) {
  outer: for (let i = Math.max(0, from); i + pat.length <= buf.length; i++) {
    for (let j = 0; j < pat.length; j++) {
      if (buf[i + j] !== pat[j]) continue outer;
    }
    return i;
  }
  return -1;
}

function tile(lens, layout) {
  const wrap = document.createElement("div");
  wrap.className = "share-tile";
  const v = document.createElement("video");
  v.autoplay = true;
  v.muted = muteState.all;
  v.playsInline = true;
  v.setAttribute("playsinline", "");
  wrap.appendChild(v);
  const label = document.createElement("div");
  label.className = "sh-label";
  label.innerHTML = `<i style="width:6px;height:6px;border-radius:50%;background:${TYPE_COLOR.person}"></i>${escapeHTML(lens.name || lens.id)}`;
  wrap.appendChild(label);
  const state = document.createElement("span");
  state.className = "sh-state";
  state.textContent = "连接中";
  wrap.appendChild(state);
  const exp = document.createElement("button");
  exp.className = "btn sm icon sh-expand";
  exp.type = "button";
  exp.title = "全屏";
  exp.innerHTML = '<svg class="ic"><use href="#i-expand"/></svg>';
  exp.onclick = () => (wrap.requestFullscreen ? wrap.requestFullscreen() : null);
  wrap.appendChild(exp);
  return { wrap, video: v, lens };
}

function escapeHTML(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

async function loadConfig() {
  const res = await fetch(base, { cache: "no-store" });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error || "看板不可用");
  }
  return res.json();
}

async function loadEvents(show) {
  if (!show) return;
  const res = await fetch(base + "/events?limit=12", { cache: "no-store" });
  if (!res.ok) return;
  const data = await res.json();
  const strip = $("shEvStrip");
  strip.innerHTML = (data.events || []).map((e) => `
    <div class="share-ev" title="${TYPE_CN[e.type] || e.type}">
      ${e.has_thumb ? `<img loading="lazy" src="${base}/thumb/${e.id}" alt="">` : `<div style="aspect-ratio:4/3;background:var(--surface-2)"></div>`}
      <div class="sh-ev-meta"><span style="color:${TYPE_COLOR[e.type] || "var(--dim)"}">${TYPE_CN[e.type] || e.type}</span><span>${ago(e.start_ms)}</span></div>
    </div>`).join("");
  $("shEvents").hidden = !(data.events || []).length;
}

let players = [];

async function boot() {
  clockEl.textContent = fmtClock(Date.now());
  setInterval(() => { clockEl.textContent = fmtClock(Date.now()); }, 1000);
  try {
    const cfg = await loadConfig();
    document.title = cfg.name + " · kanjia";
    $("shName").textContent = cfg.name;
    grid.className = "share-grid" + (cfg.lenses.length === 1 ? " n1" : "");
    grid.innerHTML = "";
    players = cfg.lenses.map((l) => {
      const t = tile(l, cfg.layout);
      grid.appendChild(t.wrap);
      const p = new SharePlayer(t.video, l.id);
      p.start();
      return p;
    });
    liveBadge.textContent = "在线";
    liveBadge.className = "badge ok";
    window.__share = { players, mime: MIME };
    await loadEvents(cfg.show_events);
    setInterval(() => loadEvents(cfg.show_events), 20000);
    // A tab that was in the background for a long time keeps dead streams.
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden) location.reload();
    });
  } catch (e) {
    grid.innerHTML = `<div class="share-error"><svg class="ic lg"><use href="#i-alert"/></svg><p>${escapeHTML(e.message || "看板不可用")}</p></div>`;
    liveBadge.textContent = "不可用";
    liveBadge.className = "badge err";
  }
}

$("shMute").onclick = () => {
  muteState.all = !muteState.all;
  $("shMute").textContent = muteState.all ? "全部静音" : "取消静音";
  for (const p of players) p.video.muted = muteState.all;
};
$("shFull").onclick = () => {
  const el = document.documentElement;
  if (document.fullscreenElement) document.exitFullscreen();
  else el.requestFullscreen && el.requestFullscreen();
};

boot();
