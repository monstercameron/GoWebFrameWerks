//go:build !js || !wasm

package pwa

import (
	"bytes"
	"encoding/json"
)

// IconSpec describes a web app manifest icon entry.
type IconSpec struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes,omitempty"`
	Type    string `json:"type,omitempty"`
	Purpose string `json:"purpose,omitempty"`
}

// ServerConfig configures server-generated PWA manifest and service worker assets.
type ServerConfig struct {
	Name            string     `json:"name"`
	ShortName       string     `json:"short_name,omitempty"`
	StartURL        string     `json:"start_url"`
	Display         string     `json:"display"`
	ThemeColor      string     `json:"theme_color,omitempty"`
	BackgroundColor string     `json:"background_color,omitempty"`
	Icons           []IconSpec `json:"icons,omitempty"`
	PrecacheURLs    []string   `json:"precache_urls,omitempty"`
	BuildHash       string     `json:"build_hash"`
}

type manifestPayload struct {
	Name            string     `json:"name"`
	ShortName       string     `json:"short_name,omitempty"`
	StartURL        string     `json:"start_url"`
	Display         string     `json:"display"`
	ThemeColor      string     `json:"theme_color,omitempty"`
	BackgroundColor string     `json:"background_color,omitempty"`
	Icons           []IconSpec `json:"icons,omitempty"`
}

func normalizeServerConfig(cfg ServerConfig) ServerConfig {
	if cfg.StartURL == "" {
		cfg.StartURL = "/"
	}
	if cfg.Display == "" {
		cfg.Display = "standalone"
	}
	if cfg.BuildHash == "" {
		cfg.BuildHash = "dev"
	}
	return cfg
}

// ManifestJSON renders a deterministic /manifest.webmanifest JSON payload.
func ManifestJSON(cfg ServerConfig) []byte {
	cfg = normalizeServerConfig(cfg)
	m := manifestPayload{
		Name:            cfg.Name,
		ShortName:       cfg.ShortName,
		StartURL:        cfg.StartURL,
		Display:         cfg.Display,
		ThemeColor:      cfg.ThemeColor,
		BackgroundColor: cfg.BackgroundColor,
		Icons:           cfg.Icons,
	}
	data, _ := json.MarshalIndent(m, "", "  ")
	return data
}

type swConfigJSON struct {
	CacheName    string   `json:"cacheName"`
	PrecacheURLs []string `json:"precacheURLs"`
}

// ServiceWorkerJS renders a deterministic, zero-eval /sw.js parameterized solely
// via embedded JSON. It precaches PrecacheURLs under fw-precache-<buildHash>,
// serves /_fw/assets/* with CacheFirst, and serves SSR HTML navigations with NetworkFirst.
func ServiceWorkerJS(cfg ServerConfig) []byte {
	cfg = normalizeServerConfig(cfg)
	precache := make([]string, len(cfg.PrecacheURLs))
	copy(precache, cfg.PrecacheURLs)
	swCfg := swConfigJSON{
		CacheName:    "fw-precache-" + cfg.BuildHash,
		PrecacheURLs: precache,
	}
	cfgJSON, _ := json.Marshal(swCfg)

	var buf bytes.Buffer
	buf.WriteString("// GoWebFrameWerks Service Worker (zero-eval, deterministic)\n")
	buf.WriteString("const FW_SW_CONFIG = ")
	buf.Write(cfgJSON)
	buf.WriteString(";\n\n")
	buf.WriteString(`self.addEventListener("install", (event) => {
  event.waitUntil(
    caches.open(FW_SW_CONFIG.cacheName).then((cache) => {
      if (!FW_SW_CONFIG.precacheURLs || FW_SW_CONFIG.precacheURLs.length === 0) {
        return undefined;
      }
      return cache.addAll(FW_SW_CONFIG.precacheURLs);
    })
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(
        keys.map((key) => {
          if (key.startsWith("fw-precache-") && key !== FW_SW_CONFIG.cacheName) {
            return caches.delete(key);
          }
          return Promise.resolve(false);
        })
      )
    ).then(() => self.clients.claim())
  );
});

self.addEventListener("message", (event) => {
  if (event.data && event.data.type === "SKIP_WAITING") {
    self.skipWaiting();
  }
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") {
    return;
  }
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) {
    return;
  }

  // CacheFirst for immutable hashed framework assets.
  if (url.pathname.startsWith("/_fw/assets/")) {
    event.respondWith(
      caches.open(FW_SW_CONFIG.cacheName).then((cache) =>
        cache.match(req).then((cached) => {
          if (cached) {
            return cached;
          }
          return fetch(req).then((resp) => {
            if (resp && resp.ok) {
              cache.put(req, resp.clone());
            }
            return resp;
          });
        })
      )
    );
    return;
  }

  // NetworkFirst for SSR HTML navigations.
  const accept = req.headers.get("accept") || "";
  if (req.mode === "navigate" || accept.includes("text/html")) {
    event.respondWith(
      fetch(req)
        .then((resp) => {
          if (resp && resp.ok) {
            const copy = resp.clone();
            caches.open(FW_SW_CONFIG.cacheName).then((cache) => cache.put(req, copy));
          }
          return resp;
        })
        .catch(() => caches.match(req))
    );
  }
});
`)
	return buf.Bytes()
}
