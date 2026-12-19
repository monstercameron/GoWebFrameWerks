//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue21BootJSONLoaderPayloads renders a route whose loader returns
// a value that encodes (a string) or fails to encode (NaN). Loader results are
// encoded by the server's JSON codec before they reach __fw_boot, so a value
// that fails to encode never gets to the boot marshal. The rendered boot JSON
// must stay valid, non-empty JSON in both cases.
func TestBugfixIssue21BootJSONLoaderPayloads(t *testing.T) {
	tests := []struct {
		name     string
		value    any
		wantBoot string
	}{
		{name: "encodable loader value is serialised", value: "hello", wantBoot: `"hello"`},
		{name: "unencodable loader value does not corrupt boot JSON", value: math.NaN(), wantBoot: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/v", router.Loaded(
				func(context.Context, *router.Context) (any, error) { return tc.value, nil },
				func(context.Context, *router.Context, rx.Read[any]) h.Node { return h.Div(h.T("v")) },
			))
			a := New(mux, WithBuildHash("b21"))
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/v", nil))
			if err != nil {
				t.Fatalf("RenderToString error: got %v, want nil", err)
			}
			if !json.Valid(res.BootJSON) || len(res.BootJSON) == 0 {
				t.Fatalf("BootJSON: got %q, want valid non-empty JSON", res.BootJSON)
			}
			if tc.wantBoot != "" && !strings.Contains(string(res.BootJSON), tc.wantBoot) {
				t.Fatalf("BootJSON: got %q, want it to contain %q", res.BootJSON, tc.wantBoot)
			}
		})
	}
}
