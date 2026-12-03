// util.js — formatting + small helpers shared by every view.

export const pad = (n, w = 2) => String(n).padStart(w, "0");

export function fmtB(n) {
  n = Number(n) || 0;
  const u = ["B", "KB", "MB", "GB", "TB", "PB"];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i ? n.toFixed(n < 10 ? 2 : 1) : n.toFixed(0)) + " " + u[i];
}

export const fmtT = (ms) => new Date(ms).toLocaleString("zh-CN", { hour12: false });
export const fmtHM = (ms) => { const d = new Date(ms); return pad(d.getHours()) + ":" + pad(d.getMinutes()); };
export const fmtHMS = (ms) => { const d = new Date(ms); return pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":" + pad(d.getSeconds()); };
export const fmtDate = (ms) => { const d = new Date(ms); return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate()); };

// fmtWhen keeps a list of events readable across days: today only needs the
// clock, anything older needs the date in front of it, and last year needs the
// year too. Same-day comparison is local-midnight based, not a 24h window, so
// 00:10 today and 23:50 yesterday never look like the same day.
export const startOfDay = (ms) => { const d = new Date(ms); d.setHours(0, 0, 0, 0); return d.getTime(); };
export const fmtWhen = (ms, nowMs = Date.now()) => {
  const d = new Date(ms);
  const hm = pad(d.getHours()) + ":" + pad(d.getMinutes());
  const today = startOfDay(nowMs);
  if (ms >= today) return hm;
  const y = new Date(today);
  y.setFullYear(y.getFullYear() - 1);
  const md = pad(d.getMonth() + 1) + "-" + pad(d.getDate()) + " " + hm;
  if (ms >= y.getTime()) return md;
  return d.getFullYear() + "-" + md;
};

// fmtDayLabel is the separator text used between event cards: today and
// yesterday get words, everything else gets a weekday so a 30 day list can be
// scanned without counting.
export function fmtDayLabel(ms, nowMs = Date.now()) {
  const today = startOfDay(nowMs);
  if (ms >= today) return "今天";
  if (ms >= today - 86400e3) return "昨天";
  const d = new Date(ms);
  const wd = "日一二三四五六"[d.getDay()];
  const y = d.getFullYear() === new Date(nowMs).getFullYear() ? "" : d.getFullYear() + " 年 ";
  return y + (d.getMonth() + 1) + " 月 " + d.getDate() + " 日 周" + wd;
}

export function fmtDur(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = s % 60;
  return h ? `${h}:${pad(m)}:${pad(x)}` : `${m}:${pad(x)}`;
}

export function fmtAgo(ms) {
  const d = Date.now() - ms;
  if (d < 60e3) return "刚刚";
  if (d < 3600e3) return Math.floor(d / 60e3) + " 分钟前";
  if (d < 86400e3) return Math.floor(d / 3600e3) + " 小时前";
  return Math.floor(d / 86400e3) + " 天前";
}

export const dayStart = (key) => new Date(key + "T00:00:00").getTime();
export const dayKey = (ms) => fmtDate(ms);
export const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

export function debounce(fn, wait = 200) {
  let t = 0;
  const wrapped = (...args) => { clearTimeout(t); t = setTimeout(() => fn(...args), wait); };
  wrapped.cancel = () => clearTimeout(t);
  return wrapped;
}

export const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export const TYPE_LABEL = { person: "人", vehicle: "车", pet: "宠物", motion: "移动", object: "物体", line: "越线", dwell: "停留" };
export const TYPE_COLOR = { person: "#f85149", vehicle: "#4493f8", pet: "#d29922", motion: "#a371f7", object: "#8b949e", line: "#38bdf8", dwell: "#fbbf24" };
export const labelOf = (t) => TYPE_LABEL[t] || t;
export const colorOf = (t) => TYPE_COLOR[t] || "#8b949e";
