const CACHE = "voice-studio-v13";
const ASSETS = ["/", "/index.html", "/styles.css", "/app.js", "/readiness.js", "/stars.js", "/manifest.webmanifest", "/setup.js", "/record.js", "/batch.js", "/style.js", "/direction-model.js", "/direction.js", "/timeline.js", "/samples.js", "/logos/kokoro.png", "/logos/qwen-light.svg", "/logos/icon-192.png", "/logos/icon-512.png", "/logos/icon-maskable-512.png"];

self.addEventListener("install", (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS)).then(() => self.skipWaiting()));
});

self.addEventListener("activate", (e) => {
  e.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k)))).then(() => self.clients.claim()));
});

self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  if (url.origin !== self.location.origin) return;
  if (e.request.method !== "GET") return;
  if (url.pathname.startsWith("/api/")) {
    e.respondWith(fetch(e.request));
    return;
  }
  e.respondWith(
    fetch(e.request).then((r) => {
      if (r.ok) {
        const copy = r.clone();
        caches.open(CACHE).then((c) => c.put(e.request, copy)).catch(() => {});
      }
      return r;
    }).catch(() => caches.match(e.request))
  );
});
