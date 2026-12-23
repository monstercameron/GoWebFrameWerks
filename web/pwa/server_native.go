//go:build !js || !wasm

package pwa

import "encoding/json"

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
	// PrecacheURLs are stored like Files without a digest. An answer that is
	// not 200, a redirect or HTML in place of another file fails the installation.
	PrecacheURLs []string `json:"precache_urls,omitempty"`
	// BuildHash names the version. It must change with every deploy, or browsers
	// keep the version they have. app.WithPWA uses the hash of the built assets
	// when it is empty.
	BuildHash string `json:"build_hash"`
	// Shell is the page that answers every navigation from the store of the
	// running version, for an app whose router works in the browser. It must be
	// the same for everybody. List it in Files too to give its SHA256.
	Shell string `json:"shell,omitempty"`
	// Network lists path prefixes that belong to the server, such as "/api/". The
	// worker never answers or stores a request under them. With Shell, list every
	// address that a link opens and that the server answers, such as a download.
	Network []string `json:"network,omitempty"`
	// Files are stored all or none when the worker installs.
	Files []File `json:"files,omitempty"`
	// CacheName is put before the names of this app's caches ("myapp-"), so that
	// several apps on one origin do not delete each other's. The worker deletes
	// only caches that start with CacheName + "fw-precache-".
	CacheName string `json:"cache_name,omitempty"`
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
