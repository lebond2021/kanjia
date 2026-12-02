// ui.js — tiny DOM layer: mount, toasts, modals, clipboard, icons.

import { esc } from "./util.js";

export { esc };

export function mount(root, html) {
  root.innerHTML = html;
  return root.firstElementChild;
}

export function el(html) {
  const t = document.createElement("template");
  t.innerHTML = html.trim();
  return t.content.firstElementChild;
}

// Icons live in the inline sprite in index.html; this only references them.
// `aria-hidden` because every icon here sits next to a text label.
export function icon(name, cls = "") {
  return `<svg class="ic ${cls}" aria-hidden="true" focusable="false"><use href="#i-${name}"/></svg>`;
}

// toast shows a transient message in the bottom-right stack. Three at a time is
// enough — beyond that they cover the page and the newest is the only one read.
export function toast(message, kind = "", ms = 3200) {
  const host = document.getElementById("toasts");
  if (!host) return;
  while (host.children.length >= 3) host.firstElementChild.remove();
  const glyph = kind === "ok" ? "check" : kind === "err" ? "alert" : kind === "warn" ? "warn" : "warn";
  const node = el(`<div class="toast ${kind}" role="status">${icon(glyph)}<span>${esc(message)}</span></div>`);
  host.appendChild(node);
  const kill = () => { node.style.opacity = "0"; setTimeout(() => node.remove(), 200); };
  const timer = setTimeout(kill, ms);
  node.addEventListener("click", () => { clearTimeout(timer); kill(); });
}

export function modal({ title = "", html = "", footer = "", wide = false, onClose } = {}) {
  const host = document.getElementById("modalHost");
  // The footer is always present, even when the caller fills it later: several
  // views call m.foot.innerHTML after the fact, and a missing node there throws
  // "Cannot set properties of null". Empty footers are hidden by CSS.
  const wrap = el(`<div class="modal">
    <div class="modal-card ${wide ? "wide" : ""}" role="dialog" aria-modal="true" aria-label="${esc(title)}">
      <div class="modal-head"><b>${esc(title)}</b>
        <button class="btn ghost icon sm" data-close aria-label="关闭">${icon("x")}</button></div>
      <div class="modal-body"></div>
      <div class="modal-foot"></div>
    </div>
  </div>`);
  wrap.querySelector(".modal-body").innerHTML = html;
  if (footer) wrap.querySelector(".modal-foot").innerHTML = footer;
  const restore = document.activeElement;
  host.appendChild(wrap);

  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    wrap.remove();
    if (restore && restore.focus) restore.focus();
    if (onClose) onClose();
  };
  wrap.addEventListener("click", (e) => { if (e.target === wrap) close(); });
  wrap.querySelectorAll("[data-close]").forEach((b) => b.addEventListener("click", close));

  // Escape closes; Tab stays inside the dialog while it is open.
  const onKey = (e) => {
    if (e.key === "Escape") { e.stopPropagation(); close(); return; }
    if (e.key !== "Tab") return;
    const items = wrap.querySelectorAll(
      'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])'
    );
    if (!items.length) return;
    const first = items[0], last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  };
  document.addEventListener("keydown", onKey, true);
  const wrappedClose = () => { document.removeEventListener("keydown", onKey, true); close(); };

  // Focus the first control so keyboard users land inside the dialog.
  const first = wrap.querySelector(
    'input:not([type=hidden]),select,textarea,button[data-close],.modal-foot .btn'
  );
  if (first) setTimeout(() => first.focus(), 0);

  return {
    root: wrap,
    body: wrap.querySelector(".modal-body"),
    foot: wrap.querySelector(".modal-foot"),
    close: wrappedClose,
    setTitle(t) {
      wrap.querySelector(".modal-head b").textContent = t;
      wrap.querySelector(".modal-card").setAttribute("aria-label", t);
    },
  };
}

export function confirmDialog({ title = "确认", text = "", okText = "确定", danger = false } = {}) {
  return new Promise((resolve) => {
    const m = modal({
      title,
      html: `<div class="hint" style="color:var(--dim);line-height:1.7">${esc(text)}</div>`,
      footer: `<button class="btn" data-no>取消</button>
               <button class="btn ${danger ? "danger solid" : "primary"}" data-yes>${esc(okText)}</button>`,
      onClose: () => resolve(false),
    });
    // Resolve BEFORE closing: modal's onClose resolves false, and the first
    // resolution wins — closing first would turn every "确定" into a cancel.
    m.foot.querySelector("[data-no]").onclick = () => { resolve(false); m.close(); };
    m.foot.querySelector("[data-yes]").onclick = () => { resolve(true); m.close(); };
  });
}

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast("已复制", "ok", 1400);
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); toast("已复制", "ok", 1400); } catch { toast("复制失败", "err"); }
    ta.remove();
  }
}

export const spinner = (text = "加载中…") => `<div class="spin-row"><div class="spinner"></div>${esc(text)}</div>`;

// Empty states name what is missing; a bare "暂无数据" reads like a bug.
export const empty = (text = "暂无数据", glyph = "alert") =>
  `<div class="empty">${icon(glyph, "lg")}<b>${esc(text)}</b></div>`;
