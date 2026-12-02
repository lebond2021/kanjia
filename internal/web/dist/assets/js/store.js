// store.js — shared state, camera/lens helpers, light polling.

import { api } from "./api.js";

export const S = {
  user: "",
  cams: [],
  info: null,
  cfg: null,
  ai: null,
  tok: null,
  loaded: false,
};

const listeners = new Set();
export function subscribe(fn) { listeners.add(fn); return () => listeners.delete(fn); }
export function emit() { listeners.forEach((fn) => { try { fn(); } catch (e) { console.error(e); } }); }

export async function loadCameras() {
  const d = await api("/api/cameras");
  S.cams = d.cameras || [];
  return S.cams;
}

export async function loadInfo() {
  S.info = await api("/api/system/info");
  return S.info;
}

export async function refreshAll() {
  await Promise.all([loadCameras(), loadInfo().catch(() => {})]);
  S.loaded = true;
  emit();
}

// lensList flattens cameras into the lenses the UI operates on.
export function lensList() {
  const out = [];
  for (const c of S.cams) {
    for (const l of c.lenses || []) {
      out.push({
        id: l.id,
        cam: c,
        lens: l,
        name: l.name || `${c.name} 镜头${l.channel}`,
        label: `${c.name} · 通道${l.channel}`,
        channel: l.channel,
      });
    }
  }
  return out;
}

export function lensMeta(id) {
  return lensList().find((x) => x.id === id) || null;
}

export function lensName(id) {
  const m = lensMeta(id);
  return m ? m.name : id;
}

export function liveStats(camID) {
  const live = (S.info && S.info.live) || [];
  return live.find((x) => x.id === camID) || null;
}

export function rtspBase() {
  const addr = (S.info && S.info.rtsp_addr) || "";
  if (!addr) return "";
  const port = addr.split(":").pop();
  return `rtsp://${location.hostname}:${port}/lens`;
}
