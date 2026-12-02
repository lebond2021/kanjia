// timeline.js — canvas timeline: recorded spans, event markers, drag-select,
// wheel zoom, hover tooltip. All times are epoch milliseconds.

import { fmtHM, fmtDur, labelOf, colorOf, clamp } from "./util.js";

const STEPS = [60e3, 300e3, 900e3, 1800e3, 3600e3, 7200e3, 6 * 3600e3];

export class Timeline {
  constructor(canvas, opts = {}) {
    this.canvas = canvas;
    this.ctx = canvas.getContext("2d");
    this.onSeek = opts.onSeek || (() => {});
    this.onSelect = opts.onSelect || (() => {});
    this.onHover = opts.onHover || (() => {});
    this.onZoom = opts.onZoom || (() => {});

    this.day = { from: 0, to: 0 };     // full extent (one day)
    this.view = { from: 0, to: 0 };    // zoom window
    this.segments = [];
    this.events = [];
    this.cursor = 0;                   // playhead
    this.hover = null;
    this.drag = null;                  // {x0, x1, moved}
    this.tip = null;

    this.bind();
    this.resize();
  }

  setDay(from, to) {
    this.day = { from, to };
    this.view = { from, to };
    this.draw();
  }

  setView(from, to) {
    const minSpan = 60e3;
    if (to - from < minSpan) to = from + minSpan;
    this.view = { from: clamp(from, this.day.from, this.day.to), to: clamp(to, this.day.from, this.day.to) };
    this.draw();
  }

  setData(segments, events) {
    this.segments = (segments || []).slice().sort((a, b) => a.start_ms - b.start_ms);
    this.events = events || [];
    this.draw();
  }

  setCursor(ms) {
    this.cursor = ms;
    this.draw();
  }

  bind() {
    const c = this.canvas;
    c.addEventListener("pointerdown", (e) => {
      c.setPointerCapture(e.pointerId);
      const x = this.x(e);
      this.drag = { x0: x, x1: x, moved: false };
    });
    c.addEventListener("pointermove", (e) => {
      const x = this.x(e);
      if (this.drag) {
        this.drag.x1 = x;
        if (Math.abs(this.drag.x1 - this.drag.x0) > 3) this.drag.moved = true;
        this.draw();
      }
      const t = this.time(x);
      this.hover = t;
      this.showTip(e, t);
      this.onHover(t);
      if (!this.drag) this.draw();
    });
    c.addEventListener("pointerup", (e) => {
      const x = this.x(e);
      const d = this.drag;
      this.drag = null;
      if (!d) return;
      if (d.moved && Math.abs(x - d.x0) > 4) {
        const a = this.time(Math.min(d.x0, x));
        const b = this.time(Math.max(d.x0, x));
        this.onSelect(a, b);
      } else {
        this.onSeek(this.time(x));
      }
      this.draw();
    });
    c.addEventListener("pointerleave", () => {
      this.hover = null;
      this.hideTip();
      this.draw();
    });
    c.addEventListener("wheel", (e) => {
      e.preventDefault();
      const t = this.time(this.x(e));
      const span = this.view.to - this.view.from;
      const factor = e.deltaY > 0 ? 1.5 : 1 / 1.5;
      const nextSpan = clamp(span * factor, 60e3, this.day.to - this.day.from);
      const ratio = (t - this.view.from) / span;
      let from = t - nextSpan * ratio;
      let to = from + nextSpan;
      if (from < this.day.from) { from = this.day.from; to = from + nextSpan; }
      if (to > this.day.to) { to = this.day.to; from = to - nextSpan; }
      this.view = { from, to };
      this.onZoom(from, to);
      this.draw();
    }, { passive: false });
    c.addEventListener("dblclick", () => {
      this.view = { ...this.day };
      this.onZoom(this.view.from, this.view.to);
      this.draw();
    });
    this.ro = new ResizeObserver(() => this.resize());
    this.ro.observe(c);
  }

  resize() {
    const dpr = Math.min(2, window.devicePixelRatio || 1);
    const w = this.canvas.clientWidth || 800;
    const h = this.canvas.clientHeight || 64;
    this.canvas.width = Math.round(w * dpr);
    this.canvas.height = Math.round(h * dpr);
    this.ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    this.w = w;
    this.h = h;
    this.draw();
  }

  x(e) {
    const r = this.canvas.getBoundingClientRect();
    return clamp(e.clientX - r.left, 0, this.w);
  }

  time(x) {
    const span = this.view.to - this.view.from;
    return this.view.from + (x / this.w) * span;
  }

  xOf(t) {
    const span = this.view.to - this.view.from || 1;
    return ((t - this.view.from) / span) * this.w;
  }

  draw() {
    const c = this.ctx;
    if (!c) return;
    const { w, h } = this;
    c.clearRect(0, 0, w, h);

    // track background
    c.fillStyle = "#141a23";
    c.fillRect(0, 18, w, h - 22);

    // ruler ticks
    const span = this.view.to - this.view.from;
    const pxPerMs = w / span;
    let step = STEPS[STEPS.length - 1];
    for (const s of STEPS) if (s * pxPerMs >= 62) { step = s; break; }
    const first = Math.ceil(this.view.from / step) * step;
    c.font = "10px -apple-system,Segoe UI,sans-serif";
    c.textBaseline = "top";
    for (let t = first; t <= this.view.to; t += step) {
      const x = Math.round(this.xOf(t)) + 0.5;
      c.strokeStyle = "#232c39";
      c.beginPath();
      c.moveTo(x, 14);
      c.lineTo(x, h - 4);
      c.stroke();
      c.fillStyle = "#7b8899";
      const label = step >= 3600e3 ? fmtHM(t) : fmtHM(t) + ":" + String(new Date(t).getSeconds()).padStart(2, "0");
      c.fillText(label, x + 3, 1);
    }

    // recorded spans
    const segY = 24, segH = h - 34;
    for (const s of this.segments) {
      const x0 = this.xOf(s.start_ms), x1 = this.xOf(s.end_ms);
      if (x1 < 0 || x0 > w) continue;
      const left = Math.max(0, x0), right = Math.min(w, x1);
      c.fillStyle = "#2f81f7";
      c.fillRect(left, segY, Math.max(1.5, right - left), segH);
    }

    // event markers
    for (const e of this.events) {
      const x = this.xOf(e.start_ms);
      if (x < -3 || x > w + 3) continue;
      c.fillStyle = colorOf(e.type);
      c.beginPath();
      c.arc(x, segY - 4, 2.6, 0, Math.PI * 2);
      c.fill();
    }

    // selection
    if (this.drag && this.drag.moved) {
      const a = Math.min(this.drag.x0, this.drag.x1), b = Math.max(this.drag.x0, this.drag.x1);
      c.fillStyle = "rgba(68,147,248,.22)";
      c.fillRect(a, 18, b - a, h - 22);
      c.strokeStyle = "rgba(68,147,248,.9)";
      c.strokeRect(a + 0.5, 18.5, b - a - 1, h - 23);
    }

    // playhead
    if (this.cursor) {
      const x = this.xOf(this.cursor);
      if (x >= 0 && x <= w) {
        c.strokeStyle = "#e7edf5";
        c.lineWidth = 1;
        c.beginPath();
        c.moveTo(x + 0.5, 14);
        c.lineTo(x + 0.5, h - 2);
        c.stroke();
        c.fillStyle = "#e7edf5";
        c.beginPath();
        c.moveTo(x, 14);
        c.lineTo(x - 4, 9);
        c.lineTo(x + 4, 9);
        c.closePath();
        c.fill();
      }
    }

    // hover line
    if (this.hover && !this.drag) {
      const x = this.xOf(this.hover);
      c.strokeStyle = "rgba(231,237,245,.22)";
      c.beginPath();
      c.moveTo(x + 0.5, 18);
      c.lineTo(x + 0.5, h - 4);
      c.stroke();
    }
  }

  showTip(e, t) {
    if (!this.tip) {
      this.tip = document.createElement("div");
      this.tip.className = "tl-tip";
      this.canvas.parentElement.appendChild(this.tip);
    }
    const seg = this.segments.find((s) => s.start_ms <= t && s.end_ms >= t);
    const near = this.events.filter((ev) => Math.abs(ev.start_ms - t) < (this.view.to - this.view.from) / 60).slice(0, 2);
    const lines = [`<b>${fmtHM(t)}</b>`];
    lines.push(seg ? `录像中 · 剩余 ${fmtDur(seg.end_ms - t)}` : "无录像");
    for (const ev of near) lines.push(`<span style="color:${colorOf(ev.type)}">●</span> ${labelOf(ev.type)} ${fmtHM(ev.start_ms)}`);
    this.tip.innerHTML = lines.join("<br>");
    const rect = this.canvas.getBoundingClientRect();
    const host = this.canvas.parentElement.getBoundingClientRect();
    let left = e.clientX - host.left + 12;
    const tw = 170;
    if (left + tw > host.width) left = host.width - tw - 6;
    this.tip.style.left = left + "px";
    this.tip.style.top = Math.max(0, e.clientY - rect.top - 58) + "px";
    this.tip.style.width = tw + "px";
  }

  hideTip() {
    if (this.tip) { this.tip.remove(); this.tip = null; }
  }

  destroy() {
    this.hideTip();
    if (this.ro) this.ro.disconnect();
  }
}
