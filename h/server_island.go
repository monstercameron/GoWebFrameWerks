package h

import "github.com/monstercameron/GoWebFrameWerks/sanitize"

type serverIslandConfig struct {
	props string
	id    string
}

// ServerIslandOption configures a ServerIsland placeholder element.
type ServerIslandOption func(*serverIslandConfig)

// ServerIslandProps attaches an encrypted props token as the data-fw-props
// attribute on the server island placeholder element.
func ServerIslandProps(encryptedProps string) ServerIslandOption {
	return func(cfg *serverIslandConfig) {
		cfg.props = encryptedProps
	}
}

// ServerIslandID attaches an HTML id attribute to the server island
// placeholder element.
func ServerIslandID(id string) ServerIslandOption {
	return func(cfg *serverIslandConfig) {
		cfg.id = id
	}
}

// ServerIsland renders a Strict-CSP-safe placeholder container for a deferred
// server-rendered fragment:
//
//	<div data-fw-server-island="<sanitized-endpoint>" [data-fw-props="..."] [id="..."]>fallback</div>
//
// The endpoint URL is validated through sanitize.URL. Disallowed schemes (such
// as javascript:, vbscript:, or data:) or empty endpoints are rejected and the
// fallback node is returned without the server island marker attribute.
func ServerIsland(endpoint string, fallback Node, opts ...ServerIslandOption) Node {
	if fallback == nil {
		fallback = None()
	}
	safeEndpoint, ok := sanitize.URL(endpoint)
	if !ok || safeEndpoint == "" {
		return fallback
	}

	var cfg serverIslandConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	items := make([]Item, 0, 4)
	items = append(items, Data("fw-server-island", safeEndpoint))
	if cfg.props != "" {
		items = append(items, Data("fw-props", cfg.props))
	}
	if cfg.id != "" {
		items = append(items, ID(cfg.id))
	}
	items = append(items, fallback)
	return Div(items...)
}
