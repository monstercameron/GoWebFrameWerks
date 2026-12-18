//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func FuzzCheckJSONDepth(f *testing.F) {
	f.Add([]byte(`{"a":[1,2,{"b":"{{{{}"}]}`))
	f.Add([]byte(`[[[[[]]]]]`))
	f.Add([]byte(`"\"[{\"\\"`))

	f.Fuzz(func(t *testing.T, data []byte) {
		_ = checkJSONDepth(data, maxJSONDepth)
	})
}

func FuzzIsValidProcName(f *testing.F) {
	f.Add("items.get")
	f.Add("a_b-c.1")
	f.Add("")
	f.Add("../etc/passwd")

	f.Fuzz(func(t *testing.T, name string) {
		ok := isValidProcName(name)
		if ok && (len(name) == 0 || len(name) > 128) {
			t.Fatalf("accepted invalid length name %q", name)
		}
	})
}

func FuzzHTTPHandlerDecode(f *testing.F) {
	f.Add([]byte(`{"id":"1","name":"ok"}`))
	f.Add([]byte(`{`))
	f.Add([]byte(`[]`))

	reg := NewRegistry()
	act := Action[testItem, testItem](reg, "fuzz.act")
	Handle(reg, act, func(_ context.Context, in testItem) (testItem, error) {
		return in, nil
	})
	h := reg.HTTPHandler()

	f.Fuzz(func(t *testing.T, body []byte) {
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/fuzz.act", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code >= 500 {
			t.Fatalf("unexpected 5xx status %d for input %q", rec.Code, body)
		}
	})
}
