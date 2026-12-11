// router.js — hash routing: #/live?lens=abc#1
//
// Every dispatch renders into its own pane. A slow view that resolves after the
// operator already navigated elsewhere writes into a detached node instead of
// clobbering the page it no longer owns.

const routes = new Map();
let current = null;
let dispose = null;

export function route(path, handler) { routes.set(path, handler); }

export function parseHash() {
  const raw = (location.hash || "#/overview").replace(/^#/, "");
  const [pathPart, queryPart = ""] = raw.split("?");
  const path = "/" + (pathPart.replace(/^\/+/, "") || "overview");
  const query = Object.fromEntries(new URLSearchParams(queryPart));
  return { path, query };
}

export function navigate(path, query = {}) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== null && v !== "") q.set(k, v);
  const s = q.toString();
  location.hash = "#" + path + (s ? "?" + s : "");
}

export function currentRoute() { return current; }

async function dispatch() {
  const r = parseHash();
  const handler = routes.get(r.path) || routes.get("/overview");
  if (dispose) { try { dispose(); } catch (e) { console.error(e); } dispose = null; }
  current = r;
  // The live stream pool reads this to decide whether a stream is "in the
  // background" and needs its own stop control.
  document.body.dataset.view = r.path;

  // A dialog opened on the previous page must not float over the next one.
  // Close it through its own Escape path so its keydown listener is removed,
  // then make sure nothing is left behind.
  const modalHost = document.getElementById("modalHost");
  if (modalHost && modalHost.childElementCount) {
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    modalHost.innerHTML = "";
  }

  const host = document.getElementById("view");
  host.innerHTML = "";
  const pane = document.createElement("div");
  pane.className = "view-pane";
  host.appendChild(pane);

  let out;
  try {
    out = await handler(pane, r.query);
  } catch (err) {
    // A view that throws used to leave an empty page with nothing but a console
    // rejection. Show it instead: a blank screen is impossible to diagnose from
    // the operator's side.
    console.error("view " + r.path + " failed", err);
    pane.innerHTML =
      '<div class="card"><h3>这个页面渲染失败</h3>' +
      '<p class="dim">' + String(err && err.message ? err.message : err) + "</p>" +
      '<pre class="code" style="white-space:pre-wrap;font-size:12px;max-height:240px;overflow:auto">' +
      String((err && err.stack) || "").replace(/[<>&]/g, (c) => ({ "<": "&lt;", ">": "&gt;", "&": "&amp;" }[c])) +
      "</pre></div>";
  }
  if (typeof out === "function") dispose = out;

  document.querySelectorAll("#nav a").forEach((a) => {
    a.classList.toggle("on", a.dataset.tab === r.path.replace(/^\//, ""));
  });
  document.title = "kanjia · " + r.path.replace(/^\//, "");
  document.dispatchEvent(new CustomEvent("kanjia:route", { detail: r }));
}

export function startRouter() {
  window.addEventListener("hashchange", dispatch);
  return dispatch();
}
