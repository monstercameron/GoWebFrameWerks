package head

import (
	"context"
	"html"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// PreloadAs identifies the resource destination type for a preload link hint.
type PreloadAs string

const (
	// AsFetch preloads fetch/XHR resources (including .wasm binaries).
	AsFetch PreloadAs = "fetch"
	// AsScript preloads classic JavaScript files.
	AsScript PreloadAs = "script"
	// AsStyle preloads CSS stylesheets.
	AsStyle PreloadAs = "style"
	// AsFont preloads web fonts.
	AsFont PreloadAs = "font"
	// AsImage preloads image assets.
	AsImage PreloadAs = "image"
	// AsDocument preloads embedded documents.
	AsDocument PreloadAs = "document"
)

// ResourceHint describes a collected document <head> resource hint <link> tag.
type ResourceHint struct {
	Rel         string
	Href        string
	As          PreloadAs
	CrossOrigin string
}

type hintKey struct {
	rel  string
	href string
}

type hintCollectorKey struct{}

// HintCollector accumulates deduplicated <link> resource hints (preload,
// modulepreload, dns-prefetch, preconnect) for SSR and programmatic <head>
// rendering. It is safe for concurrent use.
type HintCollector struct {
	mu    sync.RWMutex
	hints map[hintKey]ResourceHint
	order []hintKey
}

// NewHintCollector creates an empty HintCollector.
func NewHintCollector() *HintCollector {
	return &HintCollector{
		hints: make(map[hintKey]ResourceHint),
	}
}

// WithHints attaches a new HintCollector to ctx and returns both.
func WithHints(ctx context.Context) (context.Context, *HintCollector) {
	if ctx == nil {
		ctx = context.Background()
	}
	hc := NewHintCollector()
	return context.WithValue(ctx, hintCollectorKey{}, hc), hc
}

// HintsFromContext returns the HintCollector attached to ctx, or nil if none.
func HintsFromContext(ctx context.Context) *HintCollector {
	if ctx == nil {
		return nil
	}
	hc, _ := ctx.Value(hintCollectorKey{}).(*HintCollector)
	return hc
}

// Add sanitizes hint.Href via sanitize.URL and records hint deduplicated by
// (rel, href). Unsafe schemes (such as javascript:, vbscript:, data:) and empty
// rel/href values are rejected and ignored.
func (hc *HintCollector) Add(hint ResourceHint) {
	if hc == nil || hint.Rel == "" || hint.Href == "" {
		return
	}
	safe, ok := sanitize.URL(hint.Href)
	if !ok || safe == "" {
		return
	}
	hint.Href = safe
	key := hintKey{rel: hint.Rel, href: safe}

	hc.mu.Lock()
	if hc.hints == nil {
		hc.hints = make(map[hintKey]ResourceHint)
	}
	if _, exists := hc.hints[key]; !exists {
		hc.order = append(hc.order, key)
	}
	hc.hints[key] = hint
	hc.mu.Unlock()
}

// Snapshot returns a detached copy of all collected resource hints in insertion
// order.
func (hc *HintCollector) Snapshot() []ResourceHint {
	if hc == nil {
		return nil
	}
	hc.mu.RLock()
	defer hc.mu.RUnlock()
	if len(hc.order) == 0 {
		return nil
	}
	out := make([]ResourceHint, 0, len(hc.order))
	for _, k := range hc.order {
		out = append(out, hc.hints[k])
	}
	return out
}

// RenderHTML serializes all collected resource hints as escaped <link> tags.
func (hc *HintCollector) RenderHTML() string {
	if hc == nil {
		return ""
	}
	hc.mu.RLock()
	defer hc.mu.RUnlock()
	if len(hc.order) == 0 {
		return ""
	}
	var b strings.Builder
	for _, k := range hc.order {
		h := hc.hints[k]
		b.WriteString(`<link rel="`)
		b.WriteString(html.EscapeString(h.Rel))
		b.WriteString(`" href="`)
		b.WriteString(html.EscapeString(h.Href))
		b.WriteByte('"')
		if h.As != "" {
			b.WriteString(` as="`)
			b.WriteString(html.EscapeString(string(h.As)))
			b.WriteByte('"')
		}
		if h.CrossOrigin != "" {
			b.WriteString(` crossorigin="`)
			b.WriteString(html.EscapeString(h.CrossOrigin))
			b.WriteByte('"')
		}
		b.WriteString(` data-fw-head>`)
	}
	return b.String()
}

// PreloadResource registers a <link rel="preload" href="..." as="..."> hint on
// the HintCollector in ctx. Fetch and font preloads automatically include
// crossorigin="anonymous". Unsafe URLs are rejected via sanitize.URL, and hints
// are deduplicated by (rel, href).
func PreloadResource(ctx context.Context, href string, as PreloadAs) {
	hc := HintsFromContext(ctx)
	if hc == nil {
		return
	}
	var crossOrigin string
	if as == AsFetch || as == AsFont {
		crossOrigin = "anonymous"
	}
	hc.Add(ResourceHint{
		Rel:         "preload",
		Href:        href,
		As:          as,
		CrossOrigin: crossOrigin,
	})
}

// PreloadModule registers a <link rel="modulepreload" href="..."> hint on the
// HintCollector in ctx.
func PreloadModule(ctx context.Context, href string) {
	hc := HintsFromContext(ctx)
	if hc == nil {
		return
	}
	hc.Add(ResourceHint{
		Rel:  "modulepreload",
		Href: href,
	})
}

// PrefetchDNS registers a <link rel="dns-prefetch" href="..."> hint on the
// HintCollector in ctx.
func PrefetchDNS(ctx context.Context, origin string) {
	hc := HintsFromContext(ctx)
	if hc == nil {
		return
	}
	hc.Add(ResourceHint{
		Rel:  "dns-prefetch",
		Href: origin,
	})
}

// Preconnect registers a <link rel="preconnect" href="..."> hint on the
// HintCollector in ctx. When crossOrigin is true, crossorigin="anonymous" is
// emitted.
func Preconnect(ctx context.Context, origin string, crossOrigin bool) {
	hc := HintsFromContext(ctx)
	if hc == nil {
		return
	}
	var co string
	if crossOrigin {
		co = "anonymous"
	}
	hc.Add(ResourceHint{
		Rel:         "preconnect",
		Href:        origin,
		CrossOrigin: co,
	})
}
