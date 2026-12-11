// streams.js — live streams that outlive the view that opened them.
//
// The live wall used to own its players: leaving #/live disposed the view, and
// dispose stopped every <video>. Coming back re-negotiated four streams from
// scratch, which is why the picture went black for a few seconds every time the
// operator looked at another page.
//
// A MediaSource belongs to a <video> element, not to a route. So the element and
// its player live here, at module scope, and a tile merely borrows the element
// with attach(). Leaving the page moves the element into an off-screen keeper
// (still playing, still buffering); coming back moves it into the new tile. Same
// element, same MediaSource, same connection.

import { LivePlayer } from "./player.js";

const keeper = document.createElement("div");
keeper.id = "streamKeeper";
keeper.setAttribute("aria-hidden", "true");
keeper.style.cssText = "position:fixed;left:-9999px;top:0;width:1px;height:1px;overflow:hidden;pointer-events:none";
document.body.appendChild(keeper);

function keyOf(opts) {
  // adaptive and fixed at the same height are different streams: the pooled
  // player owns the rung, so they must not share an entry.
  return `${opts.lens}|${opts.codec || "h264"}|${opts.height || 720}|${opts.adaptive ? "auto" : "fixed"}`;
}

class Pool {
  constructor() {
    this.entries = new Map();
    this.listeners = new Set();
    this.pill = null;
    // A tab that is closed (or navigated away) must not leave four ffmpeg
    // encoders running on the box until the socket times out.
    window.addEventListener("pagehide", () => this.stopAll());
    // The router announces every completed navigation. Without this, leaving the
    // live page would hide the pill: the release happens before body.dataset.view
    // flips, so the only sync that saw the old value kept it hidden.
    document.addEventListener("kanjia:route", () => this.syncPill());
  }

  onChange(fn) {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }

  emit() {
    for (const fn of this.listeners) {
      try { fn(this); } catch (e) { console.error(e); }
    }
    this.syncPill();
  }

  get size() { return this.entries.size; }

  list() { return [...this.entries.values()]; }

  // acquire returns the entry for this lens/quality, starting a stream the first
  // time. holders counts attached tiles; it is not a lifetime count.
  acquire(opts) {
    const key = keyOf(opts);
    let e = this.entries.get(key);
    if (e) {
      e.holders++;
      this.emit();
      return e;
    }
    const video = document.createElement("video");
    video.muted = true;
    video.defaultMuted = true;
    video.playsInline = true;
    video.setAttribute("playsinline", "");
    video.autoplay = true;
    video.preload = "none";
    video.dataset.streamId = key;

    const host = document.createElement("div");
    host.appendChild(video);
    keeper.appendChild(host);

    const entry = {
      key, video, host, opts, holders: 0, state: "connecting",
      handlers: new Set(),
      player: null,
      startedAt: Date.now(),
    };
    entry.player = new LivePlayer(video, {
      lens: opts.lens,
      codec: opts.codec || "h264",
      height: opts.height || 720,
      adaptive: !!opts.adaptive,
      onAdapt: (h) => {
        entry.adapted = h;
        // tiles repaint their badge from entry.player.height, so a rung change
        // has to reach them the same way a state change does
        for (const fn of entry.handlers) {
          try { fn(entry.state, entry); } catch (err) { console.error(err); }
        }
        this.emit();
      },
      onState: (state) => {
        entry.state = state;
        for (const fn of entry.handlers) {
          try { fn(state, entry); } catch (err) { console.error(err); }
        }
        this.emit();
      },
    });
    this.entries.set(key, entry);
    entry.player.start();
    entry.holders++;
    this.emit();
    return entry;
  }

  // attach moves the live element into a tile. The MediaSource travels with it,
  // so playback continues without a reconnect.
  attach(entry, node, onState) {
    if (!entry || !node) return false;
    // Insert as the first child: the overlays are absolutely positioned and rely
    // on paint order, so a video appended last would cover the buttons.
    if (entry.video.parentElement !== node) node.insertBefore(entry.video, node.firstChild);
    if (onState) {
      entry.handlers.add(onState);
      onState(entry.state, entry);
    }
    return true;
  }

  detach(entry, onState) {
    if (!entry) return;
    if (onState) entry.handlers.delete(onState);
    if (entry.video.parentElement && entry.video.parentElement !== keeper) {
      entry.host.appendChild(entry.video);
    }
  }

  // release is what a view calls when it goes away: the tile is gone, the stream
  // is not.
  release(entry, onState) {
    if (!entry) return;
    this.detach(entry, onState);
    entry.holders = Math.max(0, entry.holders - 1);
    this.emit();
  }

  stopOne(key) {
    const e = this.entries.get(key);
    if (!e) return;
    this.entries.delete(key);
    try { e.player.stop(); } catch (_) {}
    try { e.video.removeAttribute("src"); e.video.load(); } catch (_) {}
    e.host.remove();
    this.emit();
  }

  stopAll() {
    for (const key of [...this.entries.keys()]) this.stopOne(key);
  }

  // syncPill shows a small "still playing in the background" control whenever a
  // stream is alive but the live page is not on screen. Without it, four streams
  // could keep encoding with no visible way to stop them.
  //
  // It lives in the top status area, not in a fixed bar over the page: a fixed
  // bar covered the player controls, the event list and the camera cards, and
  // padding the page cannot fix an element that is positioned against the
  // viewport (KJ-UI-R14-003). The header is on every route and is never under
  // the page content, so nothing can be covered.
  syncPill() {
    const onLive = document.body.dataset.view === "/live";
    const show = this.entries.size > 0 && !onLive;
    if (!show) {
      if (this.pill) this.pill.classList.add("hide");
      return;
    }
    if (!this.pill) {
      const el = document.createElement("div");
      el.id = "streamPill";
      el.className = "stream-pill";
      el.innerHTML = `<span class="dot"></span><span data-role="text"></span>
        <button class="btn sm ghost" type="button" data-role="stop">停止</button>`;
      el.querySelector('[data-role="stop"]').onclick = () => this.stopAll();
      const host = document.getElementById("pillHost");
      (host || document.querySelector(".top-right") || document.body).appendChild(el);
      this.pill = el;
    }
    this.pill.classList.remove("hide");
    this.pill.querySelector('[data-role="text"]').textContent = `后台 ${this.entries.size} 路播放中`;
  }
}

export const pool = new Pool();
