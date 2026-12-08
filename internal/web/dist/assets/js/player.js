// player.js — live streaming (MSE / progressive / native HLS) and seamless
// A-B segment playback for recordings.

import { mediaURL } from "./api.js";

const HEVC_MIME = 'video/mp4; codecs="hvc1.1.6.L153.90"';
const AVC_MIME = 'video/mp4; codecs="avc1.640032"'; // high@5.0 - matches the libx264 encoder
const AVC_AAC_MIME = 'video/mp4; codecs="avc1.640032, mp4a.40.2"'; // same, plus the AAC track

export function supportsHEVC(video) {
  const v = video || document.createElement("video");
  return !!(v.canPlayType(HEVC_MIME) || v.canPlayType('video/mp4; codecs="hev1.1.6.L153.90"'));
}

export function supportsMSE() {
  return typeof window.MediaSource !== "undefined" && typeof window.MediaSource.isTypeSupported === "function";
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// The transcode ladder the server offers in /hls/<lens>/master.m3u8. The
// numbers have to match runtime.HLSVariants or the player picks a rung it
// cannot actually afford.
const LADDER = [
  { height: 1080, kbps: 4000 },
  { height: 720, kbps: 2000 },
  { height: 480, kbps: 900 },
];

function ladderIndex(height) {
  let best = 1; // 720p
  let gap = Infinity;
  LADDER.forEach((v, i) => {
    const d = Math.abs(v.height - (height || 720));
    if (d < gap) { gap = d; best = i; }
  });
  return best;
}

// LivePlayer streams one lens. It prefers MediaSource (low latency, needs H.264),
// falls back to a plain <video src> and finally to native HLS (Safari/iOS).
export class LivePlayer {
  // codec: "h264" (default, server transcodes to 720p) or "hevc" (passthrough,
  // only useful when the GPU can decode 1440p and the link has headroom).
  constructor(video, { lens, codec = "h264", preferH264, height = 720, adaptive = false, onState = () => {}, onAdapt = () => {} } = {}) {
    this.video = video;
    this.lens = lens;
    this.height = height;
    this.adaptive = adaptive;
    this.autoIdx = ladderIndex(height);
    if (adaptive) this.height = LADDER[this.autoIdx].height;
    this.onAdapt = onAdapt;
    this.onState = onState;
    this.mode = "";
    this.stopped = false;
    this.retry = 0;
    this.timer = 0;
    this.reader = null;
    this.ms = null;
    this.sb = null;
    this.queue = [];
    this.appending = false;
    this.buf = new Uint8Array(0);
    this.bytes = 0;
    this.frames = 0;
    this.lastProgress = Date.now();
    this.url = "";
    // adaptation state: a stall counter, when the current rung went stable, and
    // the rungs that already proved they cannot hold this link
    this.stallWindows = 0;
    this.stableSince = 0;
    this.probeAt = 0;
    this.banned = new Map();
    this.adaptTimer = 0;

    const hevcOk = supportsHEVC(video);
    const wantH264 = codec === "h264" || preferH264 === true || !hevcOk;
    this.mime = wantH264 ? AVC_MIME : HEVC_MIME;
    this.codec = wantH264 ? "h264" : "hevc";
    this.useMSE = wantH264 && supportsMSE() && MediaSource.isTypeSupported(AVC_MIME);
    // the live stream carries an AAC track; a SourceBuffer that does not name it
    // silently drops it, so ask for both codecs whenever the browser allows.
    if (this.useMSE && MediaSource.isTypeSupported(AVC_AAC_MIME)) this.mime = AVC_AAC_MIME;
  }

  start() {
    this.stopped = false;
    clearTimeout(this.timer);
    if (this.adaptive) {
      clearInterval(this.adaptTimer);
      this.adaptTimer = setInterval(() => this.adaptTick(), 2000);
    }
    this.open();
  }

  open() {
    if (this.stopped) return;
    const v = this.video;
    v.muted = true;
    v.playsInline = true;
    v.autoplay = true;
    this.setState("connecting");
    this.lastProgress = Date.now();

    if (this.useMSE) {
      this.openMSE();
    } else if (this.codec === "hevc" && !supportsHEVC(v)) {
      this.openHLS();
    } else {
      this.openProgressive();
    }
  }

  // --- progressive fMP4 -------------------------------------------------
  openProgressive() {
    this.mode = "progressive";
    const url = this.streamURL(false);
    this.url = url;
    this.video.src = url;
    this.video.play().catch(() => {});
    this.watchdog();
  }

  openHLS() {
    this.mode = "hls";
    this.url = mediaURL(`/hls/${encodeURIComponent(this.lens)}/index.m3u8`);
    this.video.src = this.url;
    this.video.play().catch(() => {});
    this.watchdog();
  }

  // --- MediaSource ------------------------------------------------------
  async openMSE() {
    this.mode = "mse";
    const url = this.streamURL(true);
    // Fetch first: the response says whether this lens carries sound, and the
    // SourceBuffer mime has to match the init segment or the first append is
    // rejected. Lenses without a microphone have no audio track at all.
    let res;
    try {
      res = await fetch(url, { credentials: "same-origin", cache: "no-store" });
    } catch (e) {
      if (!this.stopped) this.fallback("fetch");
      return;
    }
    if (this.stopped) {
      try { res.body.cancel(); } catch (_) {}
      return;
    }
    if (!res.ok || !res.body) {
      this.fallback("http " + res.status);
      return;
    }
    if (res.headers.get("x-live-audio") === "1") {
      if (MediaSource.isTypeSupported(AVC_AAC_MIME)) this.mime = AVC_AAC_MIME;
    } else {
      this.mime = AVC_MIME;
    }
    // A camera on the small lane sends in bursts: a pause of ten seconds is
    // normal there, and restarting would throw away the GOP we already have.
    this.slowLane = res.headers.get("x-live-lane") === "low";

    const ms = new MediaSource();
    this.ms = ms;
    this.queue = [];
    this.appending = false;
    this.buf = new Uint8Array(0);
    this.url = URL.createObjectURL(ms);
    this.video.src = this.url;

    ms.addEventListener("sourceopen", () => {
      try {
        this.sb = ms.addSourceBuffer(this.mime);
      } catch (e) {
        this.recover("sourcebuffer");
        return;
      }
      this.sb.mode = "segments";
      this.sb.addEventListener("updateend", () => { this.appending = false; this.drain(); this.trim(); });
      this.sb.addEventListener("error", () => this.recover("sb-error"));
      this.fetchLoop(url, res);
    }, { once: true });

    this.video.play().catch(() => {});
    this.watchdog();
  }

  streamURL(mse) {
    const q = [];
    if (this.codec === "h264") q.push("codec=h264", "height=" + (this.height || 720));
    if (mse) q.push("mse=1");
    const base = `/api/live/${encodeURIComponent(this.lens)}`;
    const url = mediaURL(base + (q.length ? "?" + q.join("&") : ""));
    return url;
  }

  async fetchLoop(url, first) {
    let backoff = 500;
    let res = first || null;
    while (!this.stopped) {
      try {
        if (!res) {
          res = await fetch(url, { credentials: "same-origin", cache: "no-store" });
          if (!res.ok || !res.body) throw new Error("HTTP " + res.status);
        }
        this.setState("live");
        this.retry = 0;
        backoff = 500;
        const reader = res.body.getReader();
        this.reader = reader;
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          if (value) this.push(value);
        }
      } catch (e) {
        if (this.stopped) return;
      }
      res = null;
      if (this.stopped) return;
      this.setState("reconnecting");
      await sleep(backoff);
      backoff = Math.min(8000, backoff * 2);
    }
  }

  // push splits the byte stream on 'moof' boxes so every appendBuffer call gets
  // whole fragments (init segment first).
  push(chunk) {
    this.bytes += chunk.byteLength;
    this.lastProgress = Date.now();
    const merged = new Uint8Array(this.buf.length + chunk.length);
    merged.set(this.buf, 0);
    merged.set(chunk, this.buf.length);

    const marks = [];
    for (let i = 4; i + 4 <= merged.length; i++) {
      if (merged[i] === 0x6d && merged[i + 1] === 0x6f && merged[i + 2] === 0x6f && merged[i + 3] === 0x66) {
        marks.push(i - 4);
      }
    }
    if (marks.length < 2) {
      this.buf = merged;
      return;
    }
    let from = 0;
    for (let k = 1; k < marks.length; k++) {
      const to = marks[k];
      if (to > from) this.queue.push(merged.slice(from, to));
      from = to;
    }
    this.buf = merged.slice(from);
    this.drain();
  }

  drain() {
    if (this.appending || !this.sb || this.stopped) return;
    if (!this.ms || this.ms.readyState !== "open") return;
    const next = this.queue.shift();
    if (!next) return;
    try {
      this.appending = true;
      this.sb.appendBuffer(next);
      this.frames++;
    } catch (e) {
      this.appending = false;
      if (e && e.name === "QuotaExceededError") {
        this.queue.unshift(next);
        this.trim(true);
      } else {
        this.recover("append");
      }
    }
  }

  trim(force = false) {
    const sb = this.sb;
    if (!sb || sb.updating) return;
    const b = this.video.buffered;
    if (!b.length) return;
    const start = b.start(0);
    const end = b.end(b.length - 1);
    if (end - this.video.currentTime > 20) {
      this.video.currentTime = end - 1.2;
    }
    if (force || end - start > 45) {
      const cut = Math.max(start, this.video.currentTime - 15);
      if (cut > start + 1) {
        try { sb.remove(start, cut); } catch {}
      }
    }
  }

  watchdog() {
    clearInterval(this.timer);
    this.timer = setInterval(() => {
      if (this.stopped) return;
      const v = this.video;
      if (v.paused && !document.hidden) v.play().catch(() => {});
      // A camera reached through the cloud relay can take tens of seconds to
      // send its first byte. Cutting the request there only throws away the
      // connection that was about to come up, so a stream that has not started
      // yet gets a longer leash than one that went quiet mid-flight.
      const limit = this.bytes > 0 ? (this.slowLane ? 24000 : 12000) : 45000;
      if (Date.now() - this.lastProgress > limit) {
        this.lastProgress = Date.now();
        this.restart();
      }
    }, 4000);
  }

  // recover: a stream without an audio track rejects an init segment that the
  // mime promised one for. Retry MSE once with video-only codecs before
  // giving up on MSE entirely.
  recover(reason) {
    if (this.stopped) return;
    if (this.mime === AVC_AAC_MIME) {
      console.warn("live mse retry video-only", reason);
      this.mime = AVC_MIME;
      this.restart();
      return;
    }
    this.fallback(reason);
  }

  fallback(reason) {
    if (this.stopped) return;
    console.warn("live fallback", reason);
    this.cleanupMSE();
    this.useMSE = false;
    if (this.codec === "h264") this.openProgressive();
    else this.openHLS();
  }

  // --- adaptive ladder ---------------------------------------------------
  // A live pipe cannot be measured the way VOD segments can: the server only
  // sends what the camera produces, so "bytes per second" never exceeds the
  // rung you are already on. The two honest signals are stalls (go down) and a
  // long stable stretch (try one rung up, and remember if that hurt).
  adaptTick() {
    if (this.stopped || !this.adaptive || !this.useMSE) return;
    const now = Date.now();
    const v = this.video;
    const t = v.currentTime;
    // A trickle of bytes still updates lastProgress, so the watchdog stays
    // quiet while the picture is frozen. currentTime is the only thing that
    // tells the truth about whether the rung is affordable.
    const frozen = this.state === "live" && !v.paused && this.lastTime !== undefined && Math.abs(t - this.lastTime) < 0.05;
    this.lastTime = t;
    // Opening a stream takes 5-8 seconds here (the server waits for a keyframe),
    // so a fresh rung gets a grace period before it is judged.
    if (this.switchAt && now - this.switchAt < 12000) {
      this.stallWindows = 0;
      return;
    }
    if (frozen || this.state !== "live") this.stallWindows++;
    else this.stallWindows = 0;

    if (this.stallWindows >= 3) {
      this.stallWindows = 0;
      if (this.autoIdx < LADDER.length - 1) {
        // a rung that failed right after we climbed to it is not worth retrying
        if (this.probeAt && now - this.probeAt < 45000) {
          this.banned.set(LADDER[this.autoIdx].height, now);
          // only the rung we climbed into gets blamed; clearing the mark keeps
          // the next step down from banning an innocent rung
          this.probeAt = 0;
        }
        this.step(-1);
      }
      return;
    }
    if (this.state !== "live") return;
    if (!this.stableSince) this.stableSince = now;
    if (now - this.stableSince < 30000 || this.autoIdx === 0) return;
    const next = LADDER[this.autoIdx - 1].height;
    if (now - (this.banned.get(next) || 0) < 600000) return;
    if (this.probeAt && now - this.probeAt < 120000) return;
    this.probeAt = now;
    this.step(1);
  }

  step(dir) {
    const next = Math.min(LADDER.length - 1, Math.max(0, this.autoIdx + dir));
    if (next === this.autoIdx) return;
    this.autoIdx = next;
    this.height = LADDER[next].height;
    this.stallWindows = 0;
    this.stableSince = 0;
    this.lastTime = undefined;
    this.switchAt = Date.now();
    this.onAdapt(this.height);
    this.restart();
  }

  restart() {
    this.retry++;
    this.cleanupMSE();
    try { this.video.removeAttribute("src"); this.video.load(); } catch {}
    this.setState("reconnecting");
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.open(), Math.min(8000, 500 * this.retry));
  }

  cleanupMSE() {
    if (this.reader) { try { this.reader.cancel(); } catch {} this.reader = null; }
    if (this.sb) { try { if (this.ms && this.ms.readyState === "open") this.ms.endOfStream(); } catch {} this.sb = null; }
    if (this.ms) { try { URL.revokeObjectURL(this.url); } catch {} this.ms = null; }
    this.queue = [];
    this.appending = false;
    this.buf = new Uint8Array(0);
  }

  setState(state) {
    if (this.state === state) return;
    this.state = state;
    this.onState(state, this);
  }

  pause() { try { this.video.pause(); } catch {} }
  resume() { this.video.play().catch(() => {}); }

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    clearInterval(this.timer);
    clearInterval(this.adaptTimer);
    this.stopInterval && this.stopInterval();
    this.cleanupMSE();
    try { this.video.removeAttribute("src"); this.video.load(); } catch {}
  }

  stats() {
    const v = this.video;
    let fps = 0;
    if (v.getVideoPlaybackQuality) {
      const q = v.getVideoPlaybackQuality();
      fps = q.totalVideoFrames;
    }
    return { bytes: this.bytes, fps, width: v.videoWidth, height: v.videoHeight, ladder: this.adaptive ? this.height : 0 };
  }
}

// DualVideo keeps two <video> elements and swaps between them so consecutive
// recording segments play without a black frame.
export class DualVideo {
  constructor(a, b) {
    this.videos = [a, b];
    this.active = 0;
    this.rate = 1;
    this.onEnded = null;
    this.onTime = null;
    this.onState = null;
    a.addEventListener("ended", () => this.handleEnded(0));
    b.addEventListener("ended", () => this.handleEnded(1));
  }

  get current() { return this.videos[this.active]; }
  get idle() { return this.videos[1 - this.active]; }

  handleEnded(idx) {
    if (idx !== this.active) return;
    if (this.onEnded) this.onEnded(this);
  }

  // preload starts buffering the next segment on the idle element. baseMS is the
  // wall-clock time that maps to currentTime 0 once this element plays.
  preload(url, baseMS) {
    const v = this.idle;
    if (baseMS != null) v.dataset.base = String(baseMS);
    if (!url) { v.removeAttribute("src"); return; }
    if (v.dataset.url === url) return;
    v.dataset.url = url;
    v.src = url;
    v.preload = "auto";
    v.load();
  }

  // play swaps to the idle element (already preloaded) and starts playback.
  play(url, offset = 0, { autoplay = true } = {}) {
    const v = this.idle;
    if (v.dataset.url !== url) { v.src = url; v.dataset.url = url; }
    v.currentTime = offset || 0;
    v.playbackRate = this.rate;
    v.muted = true;
    const old = this.current;
    this.active = 1 - this.active;
    this.syncStyles();
    if (autoplay) v.play().catch(() => {});
    old.pause();
    old.dataset.url = "";
    // Detach the retiring element only if it is still retired: a second swap
    // within the delay makes it current again, and clearing its src then leaves
    // the player stuck at networkState 0.
    setTimeout(() => {
      if (old === this.current || old.dataset.url) return;
      try { old.removeAttribute("src"); old.load(); } catch {}
    }, 1500);
    return v;
  }

  syncStyles() {
    this.videos.forEach((v, i) => { v.style.visibility = i === this.active ? "visible" : "hidden"; });
  }

  setRate(r) {
    this.rate = r;
    this.videos.forEach((v) => { v.playbackRate = r; });
  }

  stop() {
    this.videos.forEach((v) => { try { v.pause(); v.removeAttribute("src"); v.load(); } catch {} });
  }
}

// snapshot grabs the current frame of a video element as a PNG download.
export function snapshot(video, name = "snapshot.png") {
  if (!video || !video.videoWidth) return false;
  const c = document.createElement("canvas");
  c.width = video.videoWidth;
  c.height = video.videoHeight;
  c.getContext("2d").drawImage(video, 0, 0, c.width, c.height);
  c.toBlob((blob) => {
    if (!blob) return;
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 4000);
  }, "image/png");
  return true;
}
