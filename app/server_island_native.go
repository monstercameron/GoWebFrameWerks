//go:build !js || !wasm

package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

const (
	// ServerIslandKeySize is the required AES-256 key length in bytes.
	ServerIslandKeySize = 32
	// ServerIslandPropsHeader is the HTTP header carrying encrypted island props.
	ServerIslandPropsHeader = "X-FW-Island-Props"
	// ServerIslandRoutePrefix is the default HTTP path prefix for server islands.
	ServerIslandRoutePrefix = "/_fw/islands/"
)

var (
	// ErrInvalidIslandKey is returned when the AES-256-GCM key is not 32 bytes.
	ErrInvalidIslandKey = errors.New("app: server island key must be 32 bytes")
	// ErrInvalidIslandToken is returned when an encrypted island props token is malformed or fails authentication.
	ErrInvalidIslandToken = errors.New("app: invalid encrypted server island props token")
)

// ServerIslandFunc renders a personalized server island fragment for a request.
// The encryptedProps token is forwarded verbatim so the island can decode its
// typed props via DecryptIslandProps.
type ServerIslandFunc func(ctx context.Context, encryptedProps string) (h.Node, error)

// ServerIslandScript is a Strict-CSP external JavaScript loader (< 1.5 KiB)
// that discovers all [data-fw-server-island] elements on DOMContentLoaded,
// fetches their endpoints in parallel with X-FW-Island-Props, and replaces
// their fallback HTML using the "fw" Trusted Types policy when available.
// It contains zero eval or new Function calls. Partial CSS delivered in an
// island response (script[data-fw-css-chunk]) is inserted through CSSOM into
// the page's nonced <style data-fw-css> sheet before the island is swapped in.
const ServerIslandScript = `(function(){"use strict";var p=null,w=window,d=document;if(w.trustedTypes&&w.trustedTypes.createPolicy){try{p=w.__FW_TT__||(w.__FW_TT__=w.trustedTypes.createPolicy("fw",{createHTML:function(s){return s;}}));}catch(_){}}function safe(u){return u&&(u[0]==="/"||/^https?:\/\//i.test(u));}function ca(s){try{var c=w.__FW_CSS_SEEN__||(w.__FW_CSS_SEEN__={}),st=d.querySelector("style[data-fw-css]"),sh=st&&st.sheet;if(sh)JSON.parse(s).forEach(function(r){if(!c[r.rule]){c[r.rule]=1;try{sh.insertRule(r.rule,sh.cssRules.length);}catch(_){}}});}catch(_){}}function load(el){var u=el.getAttribute("data-fw-server-island");if(!safe(u))return;var pr=el.getAttribute("data-fw-props"),hd={};if(pr)hd["X-FW-Island-Props"]=pr;fetch(u,{headers:hd,credentials:"same-origin"}).then(function(r){return r.ok?r.text():null;}).then(function(t){if(t==null)return;var tpl=d.createElement("template");tpl.innerHTML=p?p.createHTML(t):t;tpl.content.querySelectorAll("script[data-fw-css-chunk]").forEach(function(n){ca(n.textContent);n.remove();});el.replaceChildren(tpl.content);el.removeAttribute("data-fw-server-island");}).catch(function(){});}function run(){var els=d.querySelectorAll("[data-fw-server-island]");for(var i=0;i<els.length;i++)load(els[i]);}if(d.readyState==="loading"){d.addEventListener("DOMContentLoaded",run,{once:true});}else{run();}})();`

// EncryptIslandProps JSON-encodes props and seals them with AES-256-GCM using a
// random 12-byte nonce, returning a base64url-encoded (unpadded) token suitable
// for data-fw-props attributes, HTTP headers, and query strings.
func EncryptIslandProps(key []byte, props any) (string, error) {
	if len(key) != ServerIslandKeySize {
		return "", ErrInvalidIslandKey
	}
	plaintext, err := json.Marshal(props)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func openIslandProps(key []byte, token string) ([]byte, error) {
	if len(key) != ServerIslandKeySize {
		return nil, ErrInvalidIslandKey
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, ErrInvalidIslandToken
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize+gcm.Overhead() {
		return nil, ErrInvalidIslandToken
	}
	plaintext, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return nil, ErrInvalidIslandToken
	}
	return plaintext, nil
}

// DecryptIslandProps verifies and decrypts an AES-256-GCM token produced by
// EncryptIslandProps and JSON-decodes the payload into T.
func DecryptIslandProps[T any](key []byte, token string) (T, error) {
	var out T
	plaintext, err := openIslandProps(key, token)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(plaintext, &out); err != nil {
		return out, err
	}
	return out, nil
}

func extractIslandName(urlPath string) (string, bool) {
	name := urlPath
	if strings.HasPrefix(name, ServerIslandRoutePrefix) {
		name = strings.TrimPrefix(name, ServerIslandRoutePrefix)
	} else {
		name = strings.TrimPrefix(name, "/")
	}
	if !IsValidIslandName(name) {
		return "", false
	}
	return name, true
}

func readServerIslandProps(w http.ResponseWriter, r *http.Request) (string, bool) {
	if hdr := strings.TrimSpace(r.Header.Get(ServerIslandPropsHeader)); hdr != "" {
		return hdr, true
	}
	if q := strings.TrimSpace(r.URL.Query().Get("props")); q != "" {
		return q, true
	}
	if r.Method == http.MethodPost && r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, MaxIslandPropsBytes)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
				return "", false
			}
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return "", false
		}
		return strings.TrimSpace(string(raw)), true
	}
	return "", true
}

// ServerIslandHandler returns an http.Handler serving GET and POST requests to
// /_fw/islands/<name>. Props are read from the X-FW-Island-Props header, the
// "props" query parameter, or the POST request body (capped at MaxIslandPropsBytes).
//
// When key is non-empty and encrypted props are provided, the AES-256-GCM
// envelope is authenticated with key before invoking the island function.
// Responses always carry Cache-Control: private, no-store to prevent caching
// of personalized fragments and render h.Node to text/html; charset=utf-8 via
// RenderNodeSSR.
func ServerIslandHandler(key []byte, islands map[string]ServerIslandFunc) http.Handler {
	keyCopy := append([]byte(nil), key...)
	registry := make(map[string]ServerIslandFunc, len(islands))
	for name, fn := range islands {
		if fn != nil && IsValidIslandName(name) {
			registry[name] = fn
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Add("Vary", ServerIslandPropsHeader)

		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		name, ok := extractIslandName(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		fn, ok := registry[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		encryptedProps, ok := readServerIslandProps(w, r)
		if !ok {
			return
		}
		if len(keyCopy) > 0 && encryptedProps != "" {
			if _, err := openIslandProps(keyCopy, encryptedProps); err != nil {
				if errors.Is(err, ErrInvalidIslandKey) {
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
					return
				}
				http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
				return
			}
		}
		node, err := fn(r.Context(), encryptedProps)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		sink := css.NewSink()
		htmlOut := RenderNodeSSR(r.Context(), node, sink, nil, nil)
		cssScript, err := renderCSSChunkScript(sink)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		htmlOut += cssScript
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, htmlOut)
	})
}

// ServerIslandScriptHandler returns an HTTP handler that serves
// ServerIslandScript as an external JavaScript asset (e.g.
// /_fw/server_island.js) compatible with Strict CSP policies, using a
// deterministic ETag and conditional revalidation.
func ServerIslandScriptHandler() http.Handler {
	payload := []byte(ServerIslandScript)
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
