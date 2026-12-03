// Service worker for kanjia.
//
// The app is a single HTML shell plus ES modules under /assets. Everything that
// carries live data (API, media, HLS, WebSocket) must never be cached: a stale
// event list or a frozen preview is worse than a network error. So the worker
// only touches navigations and static assets.
//
// Registration passes ?v=<asset tag>, which becomes the cache name; a new build
// therefore starts with an empty cache and old ones are dropped on activate.

const VERSION = new URL(self.location.href).searchParams.get("v") || "dev";
const SHELL = "kanjia-shell-" + VERSION;
const RUNTIME = "kanjia-assets-" + VERSION;
const SHELL_ASSETS = ["/", "/manifest.webmanifest", "/icon-192.png", "/icon-512.png", "/offline.html"];

const NEVER_CACHE = ["/api/", "/media/", "/live/", "/hls/", "/ws", "/metrics", "/share", "/rtsp", "/preview"];

function isLive(path) {
  return NEVER_CACHE.some((p) => path === p || path.startsWith(p));
}

self.addEventListener("install", (event) => {
  event.waitUntil((async () => {
    const cache = await caches.open(SHELL);
    await Promise.allSettled(SHELL_ASSETS.map((u) => cache.add(new Request(u, { cache: "reload" }))));
    await self.skipWaiting();
  })());
});

self.addEventListener("activate", (event) => {
  event.waitUntil((async () => {
    const keep = new Set([SHELL, RUNTIME]);
    for (const name of await caches.keys()) {
      if (!keep.has(name) && name.startsWith("kanjia-")) await caches.delete(name);
    }
    await self.clients.claim();
  })());
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (isLive(url.pathname)) return;

  if (req.mode === "navigate") {
    event.respondWith((async () => {
      try {
        const fresh = await fetch(req);
        const cache = await caches.open(SHELL);
        cache.put("/", fresh.clone());
        return fresh;
      } catch (_) {
        const cache = await caches.open(SHELL);
        return (await cache.match("/")) || (await cache.match("/offline.html")) ||
          new Response("离线", { status: 503, headers: { "Content-Type": "text/plain; charset=utf-8" } });
      }
    })());
    return;
  }

  event.respondWith((async () => {
    const cache = await caches.open(RUNTIME);
    const hit = await cache.match(req);
    const network = fetch(req).then((res) => {
      if (res && res.ok) cache.put(req, res.clone());
      return res;
    }).catch(() => null);
    return hit || (await network) || new Response("", { status: 504 });
  })());
});
