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
//
// A press on a notification opens the url in its data, from a push payload or
// from device.NotificationOptions.URL. The worker focuses an open window of the
// app and asks its router to go there. If the page does not answer, the worker
// loads the address in that window. It opens a new window only when there is
// none. Only addresses of the worker's own origin are accepted, and a
// root-relative one is taken as a path under the worker's scope. Without a usable
// url, a press focuses the open window or opens the scope.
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
      url: fwAppURL(payload.url) ? payload.url : "",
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

// FW_ANSWER_MS is how long a page may take to say that its router opens an
// address. Firefox forgets the press after a second, and openWindow needs it.
const FW_ANSWER_MS = 700;

// fwAppURL returns the absolute address of raw in this app, or "" when raw is
// not an address of this origin. A push payload is not trusted, and the data of
// a notification can come from one. A root-relative path outside the worker's
// scope is taken as a path under it, so "/inbox" works under a base path.
function fwAppURL(raw) {
  if (typeof raw !== "string" || !raw) {
    return "";
  }
  try {
    const scope = self.registration.scope;
    const parsed = new URL(raw, scope);
    // A blob: address reports the origin that made it, so check the scheme too.
    if (!(parsed.origin === self.location.origin && parsed.protocol === self.location.protocol)) {
      return "";
    }
    const base = new URL("./", scope).pathname;
    let path = parsed.pathname;
    if (raw[0] === "/" && !(path + "/").startsWith(base)) {
      path = base + path.slice(1);
    }
    return parsed.origin + path + parsed.search + parsed.hash;
  } catch (_) {
    return "";
  }
}

// fwAskPage asks a page to open url in its router. It resolves to false when the
// page declines or does not answer, as a page of an older version does not.
function fwAskPage(client, url) {
  return new Promise((resolve) => {
    const channel = new MessageChannel();
    const done = (ok) => {
      clearTimeout(timer);
      channel.port1.close();
      resolve(ok);
    };
    const timer = setTimeout(() => done(false), FW_ANSWER_MS);
    channel.port1.onmessage = (event) => done(!!(event.data && event.data.ok));
    client.postMessage({ type: "fw-navigate", url: url }, [channel.port2]);
  });
}

// fwFocus brings a window to the front. A browser may refuse, which must not
// keep the address from opening.
function fwFocus(client) {
  return client.focus().catch(() => undefined);
}

// fwOpen shows target in an open window of the app, or in a new one when there
// is none. Without a target it focuses the open window where it is.
async function fwOpen(target) {
  const scope = self.registration.scope;
  const inApp = (client) => client.frameType !== "nested" && client.url.startsWith(scope);
  const windows = (await self.clients.matchAll({ type: "window", includeUncontrolled: true })).filter(inApp);
  const client = windows.find((c) => c.url === target) ||
    windows.find((c) => c.focused) ||
    windows.find((c) => c.visibilityState === "visible") ||
    windows[0];
  if (!client) {
    return self.clients.openWindow(target || scope);
  }
  if (!target) {
    return fwFocus(client);
  }
  const controlled = (await self.clients.matchAll({ type: "window" })).some((c) => c.id === client.id);
  if (!controlled) {
    // navigate() works only on a controlled window, and focus() uses up the
    // press that openWindow() needs. So ask first, then do one of the two.
    return (await fwAskPage(client, target)) ? fwFocus(client) : self.clients.openWindow(target);
  }
  const focused = fwFocus(client);
  if (!(await fwAskPage(client, target)) && client.url !== target) {
    await client.navigate(target);
  }
  return focused;
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  // Data is {url, data} from a push or from device.NotificationOptions.URL, and
  // a plain string from a page that set only Data.
  const data = event.notification.data;
  event.waitUntil(fwOpen(fwAppURL(data && data.url)));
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
