// main.js — boot, auth gate, routing table, light polling.

import { api, setToken, setUnauthorizedHandler, token } from "./api.js";
import { S, loadCameras, loadInfo, emit } from "./store.js";
import { route, startRouter } from "./router.js";
import { toast, modal } from "./ui.js";
import * as overview from "./views/overview.js";
import * as live from "./views/live.js";
import * as playback from "./views/playback.js";
import * as events from "./views/events.js";
import * as sync from "./views/sync.js";
import * as cameras from "./views/cameras.js";
import * as settings from "./views/settings.js";
import * as ops from "./views/ops.js";

const $ = (id) => document.getElementById(id);

function showLogin(message) {
  $("boot").classList.add("hide");
  $("app").classList.add("hide");
  $("login").classList.remove("hide");
  if (message) $("loginMsg").textContent = message;
  setTimeout(() => $("loginPass")?.focus(), 60);
}

function showApp() {
  $("boot").classList.add("hide");
  $("login").classList.add("hide");
  $("app").classList.remove("hide");
}

// A brand-new account must set its own password before anything else works.
function showPasswordChange() {
  $("boot").classList.add("hide");
  $("app").classList.add("hide");
  $("login").classList.remove("hide");
  $("loginForm").classList.add("hide");
  $("pwForm").classList.remove("hide");
  $("pwMsg").textContent = "";
  setTimeout(() => $("pwOld")?.focus(), 60);
}

$("pwForm").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const oldPw = $("pwOld").value;
  const pw = $("pwNew").value;
  if (pw.length < 8) { $("pwMsg").textContent = "新密码至少 8 位"; return; }
  if (pw !== $("pwNew2").value) { $("pwMsg").textContent = "两次输入的新密码不一致"; return; }
  try {
    await api("/api/auth/password", { method: "POST", body: { old: oldPw, new: pw } });
    $("pwForm").classList.add("hide");
    $("loginForm").classList.remove("hide");
    $("pwOld").value = ""; $("pwNew").value = ""; $("pwNew2").value = "";
    toast("密码已修改", "ok", 3000);
    await boot();
  } catch (e) {
    $("pwMsg").textContent = e.message || "修改失败";
  }
});

let pollTimer = 0;
function startPolling() {
  stopPolling();
  const tick = async () => {
    if (document.hidden) return;
    try {
      await loadInfo();
      emit();
      $("netChip").className = "chip live";
      $("netChip").title = "已连接";
    } catch {
      $("netChip").className = "chip bad";
      $("netChip").title = "连接中断";
    }
  };
  pollTimer = setInterval(tick, 5000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) tick(); });
}

function stopPolling() {
  if (pollTimer) clearInterval(pollTimer);
  pollTimer = 0;
}

async function boot() {
  setUnauthorizedHandler(() => {
    stopPolling();
    showLogin("登录已失效，请重新登录");
  });

  if (!token()) return showLogin();

  try {
    const st = await api("/api/auth/status");
    if (!st.authenticated) return showLogin();
    S.user = st.username || "admin";
    $("who").textContent = S.user;
    if (st.must_change_password) {
      // The backend answers 403 password_change_required to everything except
      // the password endpoint until this is cleared, so the app behind it would
      // be a shell of empty panels. Ask for the new password first.
      return showPasswordChange();
    }
    showApp();
    await loadCameras().catch(() => {});
    await loadInfo().catch(() => {});
    startPolling();
    await startRouter();
    api("/api/version").then((v) => { $("ver").textContent = v.version || ""; }).catch(() => {});
  } catch (e) {
    showLogin(e.message || "启动失败");
  }
}

$("loginForm").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const btn = $("loginBtn");
  const msg = $("loginMsg");
  btn.disabled = true;
  msg.className = "msg";
  msg.textContent = "正在登录…";
  try {
    const d = await api("/api/auth/login", {
      method: "POST",
      body: {
        username: $("loginUser").value.trim(),
        password: $("loginPass").value,
        code: ($("loginCode") ? $("loginCode").value.trim() : ""),
      },
    });
    setToken(d.token);
    $("loginPass").value = "";
    if ($("loginCode")) $("loginCode").value = "";
    $("loginCodeWrap").classList.add("hide");
    msg.textContent = "";
    await boot();
    if (location.hash) window.dispatchEvent(new HashChangeEvent("hashchange"));
  } catch (e) {
    // The password was accepted but the account has an authenticator enrolled:
    // show the code field instead of an error, and keep the password so a
    // second submit is one keystroke away.
    if (e.code === "totp_required" || e.code === "totp_invalid") {
      $("loginCodeWrap").classList.remove("hide");
      $("loginCode").focus();
      msg.className = e.code === "totp_invalid" ? "msg err" : "msg";
      msg.textContent = e.code === "totp_invalid" ? "动态验证码不正确" : "请输入验证器里的 6 位验证码";
    } else {
      msg.className = "msg err";
      msg.textContent = e.status === 429 ? "尝试过于频繁，请稍后再试" : (e.message || "登录失败");
    }
  } finally {
    btn.disabled = false;
  }
});

$("logoutBtn").addEventListener("click", async () => {
  try { await api("/api/auth/logout", { method: "POST" }); } catch {}
  setToken("");
  stopPolling();
  location.hash = "";
  showLogin();
});

// Phones keep five entries on the tab bar (概览/实时/回放/事件/更多). The rest are
// the same routes behind one sheet, so bookmarks and deep links keep working and
// nothing gains an extra tap that used to be one.
const MORE_ITEMS = [
  ["#/sync", "多镜头", "同一时间点对照回放多路画面"],
  ["#/cameras", "相机", "设备、镜头与检测设置"],
  ["#/ops", "运维", "审计日志、媒体状态与磁盘"],
  ["#/settings", "设置", "录像、检测、账号与维护"],
];

function openMore() {
  const btn = $("navMore");
  const html = `<div class="more-list">${MORE_ITEMS.map(([href, title, desc]) =>
    `<a class="more-item" href="${href}"><b>${title}</b><span>${desc}</span></a>`).join("")}</div>`;
  const m = modal({ title: "更多", html, onClose: () => btn.setAttribute("aria-expanded", "false") });
  btn.setAttribute("aria-expanded", "true");
  m.root.querySelectorAll(".more-item").forEach((a) => a.addEventListener("click", () => m.close()));
}

$("navMore").addEventListener("click", openMore);

route("/overview", overview.render);
route("/live", live.render);
route("/playback", playback.render);
route("/sync", sync.render);
route("/events", events.render);
route("/cameras", cameras.render);
route("/ops", ops.render);
route("/settings", settings.render);

// Offline shell. Service workers only run in a secure context, so this is a
// no-op on plain http://<lan-ip>; the app keeps working exactly as before and
// the manifest simply stays inert until the instance sits behind TLS.
if ("serviceWorker" in navigator) {
  const tag = new URL(import.meta.url).searchParams.get("v") || "";
  const url = "/sw.js" + (tag ? "?v=" + encodeURIComponent(tag) : "");
  navigator.serviceWorker.register(url).catch(() => {});
}

boot();
