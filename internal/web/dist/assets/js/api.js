// api.js — one fetch wrapper: bearer token, JSON, 401 handling, typed errors.

export class ApiError extends Error {
  constructor(message, status, code) {
    super(message);
    this.name = "ApiError";
    this.status = status || 0;
    this.code = code || "";
  }
}

let onUnauthorized = () => {};
export const setUnauthorizedHandler = (fn) => { onUnauthorized = fn; };

export const token = () => localStorage.getItem("kanjia_token") || "";
export const setToken = (t) => {
  if (t) localStorage.setItem("kanjia_token", t);
  else localStorage.removeItem("kanjia_token");
};

// mediaURL builds a same-origin URL for <img>/<video> tags, where no header can
// be sent: the session token rides in the query string instead.
export function mediaURL(path) {
  const t = token();
  return path + (path.includes("?") ? "&" : "?") + "t=" + encodeURIComponent(t);
}

export async function api(path, opts = {}) {
  const { method = "GET", body, signal, headers = {}, timeout = 30000 } = opts;
  const h = Object.assign({ Accept: "application/json" }, headers);
  const t = token();
  if (t) h.Authorization = "Bearer " + t;
  let payload;
  if (typeof FormData !== "undefined" && body instanceof FormData) {
    // Multipart: the browser must set Content-Type with the boundary itself.
    payload = body;
  } else if (body !== undefined && body !== null) {
    h["Content-Type"] = "application/json";
    payload = typeof body === "string" ? body : JSON.stringify(body);
  }

  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeout);
  if (signal) signal.addEventListener("abort", () => ctrl.abort(), { once: true });

  let res;
  try {
    res = await fetch(path, { method, headers: h, body: payload, signal: ctrl.signal, credentials: "same-origin" });
  } catch (e) {
    clearTimeout(timer);
    if (e.name === "AbortError") throw new ApiError("请求已取消", 0, "aborted");
    throw new ApiError("无法连接服务器", 0, "network");
  }
  clearTimeout(timer);

  const text = await res.text();
  let data = null;
  if (text) { try { data = JSON.parse(text); } catch { data = text; } }

  if (res.status === 401) {
    // The login endpoint answers 401 for "password ok, code needed" too. That
    // is not an expired session: nobody was signed in yet, and kicking the
    // caller back to the login screen would swallow the reason.
    const code = (data && data.code) || "";
    if (code === "totp_required" || code === "totp_invalid") {
      throw new ApiError((data && data.error) || "需要动态验证码", 401, code);
    }
    // No token was sent, so this is a login attempt and not a dead session:
    // answering "session expired" to somebody who just mistyped the password
    // is false, and it hides the reason the server gave.
    if (!t) {
      throw new ApiError("用户名或密码不正确", 401, code || "unauthorized");
    }
    // A request issued before a fresh login can land after it; only the token
    // that actually failed is allowed to clear the session.
    if (token() === t) {
      setToken("");
      onUnauthorized();
    }
    throw new ApiError("登录已失效", 401, "unauthorized");
  }
  if (!res.ok) {
    const msg = (data && (data.error || data.message)) || `HTTP ${res.status}`;
    throw new ApiError(msg, res.status, (data && data.code) || "");
  }
  return data;
}

// download fetches a URL with the bearer token and saves it as a file.
export async function download(url, filename) {
  const t = token();
  const res = await fetch(url, { headers: t ? { Authorization: "Bearer " + t } : {} });
  if (!res.ok) throw new ApiError(`下载失败 HTTP ${res.status}`, res.status);
  const blob = await res.blob();
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 4000);
}

// downloadStream is download with a byte counter and a cancel path.
//
// The export endpoint streams a fragmented MP4 and does not send
// Content-Length (the length depends on how many segments have footage), so
// there is no honest percentage: onProgress reports bytes received and
// total === 0. Callers must show "已接收 N" rather than a fake progress bar.
// Aborting the signal stops the fetch, which makes the server's write fail and
// its export process exit — the temp work is per-request, so nothing leaks.
export async function downloadStream(url, filename, { onProgress, signal } = {}) {
  const t = token();
  const res = await fetch(url, {
    headers: t ? { Authorization: "Bearer " + t } : {},
    signal,
  });
  if (!res.ok) throw new ApiError(`导出失败 HTTP ${res.status}`, res.status);
  const total = Number(res.headers.get("Content-Length") || 0);
  const reader = res.body.getReader();
  const chunks = [];
  let got = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
    got += value.byteLength;
    if (onProgress) onProgress(got, total);
  }
  const blob = new Blob(chunks, { type: "video/mp4" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 4000);
  return got;
}
