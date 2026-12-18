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

// ShareTargetFileConfig describes an accepted file input group for Web Share Target.
type ShareTargetFileConfig struct {
	Name   string   `json:"name"`
	Accept []string `json:"accept"`
}

// ShareTargetParamsConfig maps shared title/text/url/files fields to request parameters.
type ShareTargetParamsConfig struct {
	Title string                  `json:"title,omitempty"`
	Text  string                  `json:"text,omitempty"`
	URL   string                  `json:"url,omitempty"`
	Files []ShareTargetFileConfig `json:"files,omitempty"`
}

// ShareTargetConfig configures the Web Share Target API manifest entry.
type ShareTargetConfig struct {
	Action  string                  `json:"action"`
	Method  string                  `json:"method,omitempty"`
	Enctype string                  `json:"enctype,omitempty"`
	Params  ShareTargetParamsConfig `json:"params"`
}

// FileHandlerConfig configures a PWA File Handling API manifest entry.
type FileHandlerConfig struct {
	Action     string              `json:"action"`
	Accept     map[string][]string `json:"accept"`
	Icons      []IconSpec          `json:"icons,omitempty"`
	LaunchType string              `json:"launch_type,omitempty"`
}

// ProtocolHandlerConfig configures a custom URL protocol handler manifest entry.
type ProtocolHandlerConfig struct {
	Protocol string `json:"protocol"`
	URL      string `json:"url"`
}

// ServerConfig configures server-generated PWA manifest and service worker assets.
type ServerConfig struct {
	Name             string                  `json:"name"`
	ShortName        string                  `json:"short_name,omitempty"`
	StartURL         string                  `json:"start_url"`
	Display          string                  `json:"display"`
	ThemeColor       string                  `json:"theme_color,omitempty"`
	BackgroundColor  string                  `json:"background_color,omitempty"`
	Icons            []IconSpec              `json:"icons,omitempty"`
	ShareTarget      *ShareTargetConfig      `json:"share_target,omitempty"`
	FileHandlers     []FileHandlerConfig     `json:"file_handlers,omitempty"`
	ProtocolHandlers []ProtocolHandlerConfig `json:"protocol_handlers,omitempty"`
	PrecacheURLs     []string                `json:"precache_urls,omitempty"`
	BuildHash        string                  `json:"build_hash"`
}

// ManifestConfig is an alias for ServerConfig for callers constructing manifest-only configs.
type ManifestConfig = ServerConfig

type manifestPayload struct {
	Name             string                  `json:"name"`
	ShortName        string                  `json:"short_name,omitempty"`
	StartURL         string                  `json:"start_url"`
	Display          string                  `json:"display"`
	ThemeColor       string                  `json:"theme_color,omitempty"`
	BackgroundColor  string                  `json:"background_color,omitempty"`
	Icons            []IconSpec              `json:"icons,omitempty"`
	ShareTarget      *ShareTargetConfig      `json:"share_target,omitempty"`
	FileHandlers     []FileHandlerConfig     `json:"file_handlers,omitempty"`
	ProtocolHandlers []ProtocolHandlerConfig `json:"protocol_handlers,omitempty"`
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
		Name:             cfg.Name,
		ShortName:        cfg.ShortName,
		StartURL:         cfg.StartURL,
		Display:          cfg.Display,
		ThemeColor:       cfg.ThemeColor,
		BackgroundColor:  cfg.BackgroundColor,
		Icons:            cfg.Icons,
		ShareTarget:      cfg.ShareTarget,
		FileHandlers:     cfg.FileHandlers,
		ProtocolHandlers: cfg.ProtocolHandlers,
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

self.addEventListener("push", (event) => {
  let payload = {};
  if (event.data) {
    try {
      payload = event.data.json() || {};
    } catch (_) {
      try {
        payload = { body: event.data.text() };
      } catch (_) {
        payload = {};
      }
    }
  }
  const title = (typeof payload.title === "string" && payload.title) ? payload.title : "Notification";
  const options = {
    body: typeof payload.body === "string" ? payload.body : "",
    data: {
      url: typeof payload.url === "string" ? payload.url : "/",
      data: payload.data !== undefined ? payload.data : ""
    }
  };
  if (typeof payload.icon === "string" && payload.icon) {
    options.icon = payload.icon;
  }
  if (typeof payload.badge === "string" && payload.badge) {
    options.badge = payload.badge;
  }
  if (typeof payload.tag === "string" && payload.tag) {
    options.tag = payload.tag;
  }
  event.waitUntil(self.registration.showNotification(title, options));
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const rawUrl = (event.notification.data && typeof event.notification.data.url === "string" && event.notification.data.url) || "/";
  let targetUrl = self.location.origin + "/";
  try {
    const parsed = new URL(rawUrl, self.location.origin);
    if (parsed.origin === self.location.origin) {
      targetUrl = parsed.href;
    }
  } catch (_) {}

  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windowClients) => {
      for (let i = 0; i < windowClients.length; i++) {
        const client = windowClients[i];
        if (client.url === targetUrl && typeof client.focus === "function") {
          return client.focus();
        }
      }
      if (typeof self.clients.openWindow === "function") {
        return self.clients.openWindow(targetUrl);
      }
      return undefined;
    })
  );
});

self.addEventListener("sync", (event) => {
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windowClients) => {
      for (let i = 0; i < windowClients.length; i++) {
        windowClients[i].postMessage({ type: "fw-bg-sync", tag: event.tag });
      }
    })
  );
});

self.addEventListener("periodicsync", (event) => {
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windowClients) => {
      for (let i = 0; i < windowClients.length; i++) {
        windowClients[i].postMessage({ type: "fw-periodic-sync", tag: event.tag });
      }
    })
  );
});
`)
	return buf.Bytes()
}
