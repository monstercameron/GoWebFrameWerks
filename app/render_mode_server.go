//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// MaxAutoRequestBytes caps POST /_fw/auto request bodies at 64 KiB.
const MaxAutoRequestBytes = 64 * 1024

// AutoActionRequest represents a server-driven interaction sent to POST /_fw/auto.
type AutoActionRequest struct {
	Component string            `json:"component"`
	Action    string            `json:"action"`
	Values    map[string]string `json:"values,omitempty"`
	State     string            `json:"state,omitempty"`
}

// AutoHandlerFunc handles an interactive server/auto component action and
// returns the updated component fragment node to render as HTML.
type AutoHandlerFunc func(ctx context.Context, req AutoActionRequest) (h.Node, error)

type autoWireRequest struct {
	Component string            `json:"component"`
	Action    string            `json:"action"`
	Values    map[string]string `json:"values"`
	FormData  map[string]string `json:"formData"`
	State     string            `json:"state"`
}

// AutoBridgeHandler returns an HTTP handler that serves AutoBridgeScript as an
// external Strict-CSP JavaScript asset with ETag caching.
func AutoBridgeHandler() http.Handler {
	payload := []byte(AutoBridgeScript)
	etag := bootReplayETag(payload)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
		w.Header().Set("ETag", etag)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if bootReplayETagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(payload)
		}
	})
}

// NewAutoServerHandler builds the CSRF-protected POST /_fw/auto handler that
// dispatches server-driven component actions and renders the returned h.Node
// fragment via RenderNodeSSR.
func NewAutoServerHandler(handlers map[string]AutoHandlerFunc) http.Handler {
	table := make(map[string]AutoHandlerFunc, len(handlers))
	for k, fn := range handlers {
		if k != "" && fn != nil {
			table[k] = fn
		}
	}

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "cross-origin request blocked", http.StatusForbidden)
	}))

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, MaxAutoRequestBytes)
		var wire autoWireRequest
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(&wire); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid JSON request body", http.StatusBadRequest)
			return
		}
		// Reject trailing tokens after the JSON object.
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid JSON request body", http.StatusBadRequest)
			return
		}

		component := strings.TrimSpace(wire.Component)
		if component == "" {
			http.Error(w, "missing component", http.StatusBadRequest)
			return
		}

		fn, ok := table[component]
		if !ok || fn == nil {
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}

		var values map[string]string
		if len(wire.FormData) > 0 || len(wire.Values) > 0 {
			values = make(map[string]string, len(wire.FormData)+len(wire.Values))
			maps.Copy(values, wire.FormData)
			maps.Copy(values, wire.Values)
		}

		req := AutoActionRequest{
			Component: component,
			Action:    wire.Action,
			Values:    values,
			State:     wire.State,
		}

		node, err := fn(r.Context(), req)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		rendered := ""
		if node != nil {
			rendered = RenderNodeSSR(r.Context(), node, nil, nil, nil)
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, rendered)
	})

	return cop.Handler(inner)
}
