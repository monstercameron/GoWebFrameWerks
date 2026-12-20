//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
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

// bugfixIssue21Errors collects errors delivered to app.WithOnError.
type bugfixIssue21Errors struct {
	mu   sync.Mutex
	errs []error
}

func (c *bugfixIssue21Errors) record(_ context.Context, err error) {
	c.mu.Lock()
	c.errs = append(c.errs, err)
	c.mu.Unlock()
}

func (c *bugfixIssue21Errors) snapshot() []error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]error(nil), c.errs...)
}

// bugfixIssue21Codec returns fixed bytes from Marshal so a test can choose the
// exact loader payload that reaches the SSR boot record.
type bugfixIssue21Codec struct {
	out []byte
}

func (c bugfixIssue21Codec) Marshal(any) ([]byte, error) {
	return c.out, nil
}

func (c bugfixIssue21Codec) Unmarshal([]byte, any) error {
	return errors.New("unused")
}

type bugfixIssue21Comp struct{ label string }

func (c *bugfixIssue21Comp) View(context.Context) h.Node { return h.T(c.label) }

// bugfixIssue21BootPayload renders a loaded route whose loader payload is out,
// then runs buildBootJSON on the resolved match and decodes the result.
func bugfixIssue21BootPayload(t *testing.T, out []byte, errs *bugfixIssue21Errors) bootPayload {
	t.Helper()
	m := router.New()
	m.Handle("/items/{id}", router.LoadedPage(
		func(_ context.Context, rc *router.Context) (string, error) {
			return "item-" + rc.PeekPathValue("id"), nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) router.Component {
			return &bugfixIssue21Comp{label: data.Peek()}
		},
	))
	ssrRC := router.NewContext(m, router.Location{Path: "/items/42"})
	ssrRC.SetCodec(bugfixIssue21Codec{out: out})
	res, err := m.Resolve(router.WithContext(context.Background(), ssrRC), "/items/42")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	if _, err := res.Render(context.Background()); err != nil {
		t.Fatalf("Render error: %v", err)
	}
	a := New(m, WithOnError(errs.record))
	raw := a.buildBootJSON(context.Background(), res, http.StatusOK, nil, "en", "bugfix-build")
	var boot bootPayload
	if err := json.Unmarshal(raw, &boot); err != nil {
		t.Fatalf("buildBootJSON produced invalid JSON: %v (raw=%q)", err, raw)
	}
	return boot
}

// TestBugfixIssue21BootJSONLoaderValidity covers #21 (APP-10): a loader payload
// that is not valid JSON must be left out of __fw_boot and reported with
// FW-HYDRATE-BOOT-CORRUPT, while the rest of the boot document stays valid.
// Valid loader payloads are kept and not reported.
func TestBugfixIssue21BootJSONLoaderValidity(t *testing.T) {
	cases := []struct {
		name        string
		out         []byte
		wantLoaders int
		wantReports int
	}{
		{name: "invalid loader JSON is skipped and reported", out: []byte("{not json"), wantLoaders: 0, wantReports: 1},
		{name: "valid loader JSON is kept and not reported", out: []byte(`"item-42"`), wantLoaders: 1, wantReports: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errs bugfixIssue21Errors
			boot := bugfixIssue21BootPayload(t, tc.out, &errs)

			if got := len(boot.Route.Loaders); got != tc.wantLoaders {
				t.Fatalf("loaders count got %d, want %d", got, tc.wantLoaders)
			}
			if boot.Route.Pattern != "/items/{id}" || boot.Build != "bugfix-build" || boot.Locale != "en" {
				t.Fatalf("boot fields got pattern=%q build=%q locale=%q, want pattern=%q build=%q locale=%q",
					boot.Route.Pattern, boot.Build, boot.Locale, "/items/{id}", "bugfix-build", "en")
			}

			got := errs.snapshot()
			if len(got) != tc.wantReports {
				t.Fatalf("onError calls got %d, want %d", len(got), tc.wantReports)
			}
			for _, err := range got {
				code, ok := errcode.CodeOf(err)
				if !ok || code != errcode.HydrateBootCorrupt {
					t.Fatalf("reported code got (%q, %v), want (%q, true) (err=%v)", code, ok, errcode.HydrateBootCorrupt, err)
				}
				if string(code) != "FW-HYDRATE-BOOT-CORRUPT" {
					t.Fatalf("reported code string got %q, want %q", string(code), "FW-HYDRATE-BOOT-CORRUPT")
				}
			}
		})
	}
}
