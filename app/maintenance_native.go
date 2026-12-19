//go:build !js || !wasm

package app

import (
	"encoding/json"
	"html"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	headerFWMaintenance           = "X-FW-Maintenance"
	defaultMaintenanceMessage     = "Scheduled maintenance in progress. Writes are temporarily disabled."
	defaultMaintenanceRetryAfter  = 5 * time.Minute
	maintenanceErrorCode          = string(errcode.AppMaintenance)
	readOnlyMaintenanceJSONErrMsg = "service in read-only maintenance mode"
)

// MaintenanceOption configures WithMaintenanceMode.
type MaintenanceOption func(*maintenanceConfig)

type maintenanceConfig struct {
	enabled    func() bool
	message    string
	retryAfter time.Duration
	readOnly   bool
}

func (c maintenanceConfig) retryAfterSeconds() string {
	d := c.retryAfter
	if d <= 0 {
		d = defaultMaintenanceRetryAfter
	}
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return strconv.Itoa(secs)
}

func (c maintenanceConfig) effectiveMessage() string {
	if c.message == "" {
		return defaultMaintenanceMessage
	}
	return c.message
}

// WithMaintenanceMessage overrides the user-facing message shown on the HTML
// maintenance page and in full-maintenance JSON responses.
func WithMaintenanceMessage(msg string) MaintenanceOption {
	return func(c *maintenanceConfig) {
		c.message = msg
	}
}

// WithMaintenanceRetryAfter overrides the Retry-After header duration emitted
// on 503 maintenance responses (default 5m, emitted as integer seconds).
func WithMaintenanceRetryAfter(d time.Duration) MaintenanceOption {
	return func(c *maintenanceConfig) {
		if d > 0 {
			c.retryAfter = d
		}
	}
}

// WithMaintenanceReadOnly toggles read-only maintenance mode. When true,
// GET/HEAD pages and GET queries continue serving with X-FW-Maintenance: read-only
// while mutating POST/PUT/PATCH/DELETE requests return 503 Service Unavailable.
// When false (default), full maintenance mode returns 503 for non-healthcheck,
// non-metrics, and non-asset requests.
func WithMaintenanceReadOnly(readOnly bool) MaintenanceOption {
	return func(c *maintenanceConfig) {
		c.readOnly = readOnly
	}
}

// WithMaintenanceMode enables dynamic maintenance or read-only mode on the
// HTTP handler returned by App.Handler. The enabled predicate is evaluated per
// request so operators can toggle maintenance without restarting the server.
func WithMaintenanceMode(enabled func() bool, opts ...MaintenanceOption) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		mc := maintenanceConfig{
			enabled:    enabled,
			message:    defaultMaintenanceMessage,
			retryAfter: defaultMaintenanceRetryAfter,
		}
		for _, opt := range opts {
			if opt != nil {
				opt(&mc)
			}
		}
		c.maintenance = mc
	})
}

func isMaintenanceBypassPath(p, livePath, readyPath string) bool {
	if p == "/healthz" || p == "/readyz" || p == defaultMetricsPath {
		return true
	}
	if livePath != "" && p == livePath {
		return true
	}
	if readyPath != "" && p == readyPath {
		return true
	}
	if strings.HasPrefix(p, "/_fw/assets/") {
		return true
	}
	return false
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func acceptsHTML(r *http.Request) bool {
	// Guard nil r.URL and evaluate all Accept header lines honoring q=0 per RFC 9110 §12.5.1.
	if r == nil || r.URL == nil {
		return false
	}
	if isRPCOrAPIPath(r.URL.Path) {
		return false
	}
	qMap, _, _ := parseAcceptEncodingValues(r.Header.Values("Accept"))
	q, ok := qMap["text/html"]
	return ok && q > 0
}

// handleMaintenanceMode enforces configured maintenance/read-only mode and
// returns true if it wrote a 503 response and handled the request.
func handleMaintenanceMode(
	w http.ResponseWriter,
	r *http.Request,
	cfg maintenanceConfig,
	livePath, readyPath string,
	nonceFn func(*http.Request) string,
	coiEnabled bool,
	coepMode COEPMode,
) bool {
	if cfg.enabled == nil || !cfg.enabled() {
		return false
	}
	p := r.URL.Path
	if isMaintenanceBypassPath(p, livePath, readyPath) {
		return false
	}

	if cfg.readOnly {
		w.Header().Set(headerFWMaintenance, "read-only")
		if !isMutatingMethod(r.Method) {
			return false
		}
		w.Header().Set(headerRetryAfter, cfg.retryAfterSeconds())
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"` + readOnlyMaintenanceJSONErrMsg + `","code":"` + maintenanceErrorCode + `"}`))
		return true
	}

	retryAfter := cfg.retryAfterSeconds()
	msg := cfg.effectiveMessage()
	w.Header().Set(headerFWMaintenance, "maintenance")
	w.Header().Set(headerRetryAfter, retryAfter)
	w.Header().Set("Cache-Control", "no-store")

	if acceptsHTML(r) {
		nonce := ""
		if nonceFn != nil {
			nonce = nonceFn(r)
		}
		applySecurityHeaders(w.Header(), nonce, coiEnabled, coepMode)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		escaped := html.EscapeString(msg)
		page := `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Maintenance</title></head><body><main role="status" aria-live="polite"><h1>Service Temporarily Unavailable</h1><p>` + escaped + `</p></main></body></html>`
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(page))
		}
		return true
	}

	body, _ := json.Marshal(struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}{
		Error: msg,
		Code:  maintenanceErrorCode,
	})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusServiceUnavailable)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	return true
}
