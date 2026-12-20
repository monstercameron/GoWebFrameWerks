//go:build (!js || !wasm) && fwexp && go1.27

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestUUIDv7RequestIDs(t *testing.T) {
	if !UsingUUIDv7RequestIDs() {
		t.Fatal("UsingUUIDv7RequestIDs() = false, want true")
	}

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.H1(h.T("uuidv7"))
	})

	a := New(mux, WithBuildHash("rel-uuidv7"))
	handler := a.Handler(WithSSRMode(SSRBuffered))

	var prev uuid.UUID
	var prevStr string

	// The fake clock inside the bubble advances the UUIDv7 millisecond timestamp
	// between requests without a real sleep.
	synctest.Test(t, func(t *testing.T) {
		for i := 0; i < 5; i++ {
			if i > 0 {
				time.Sleep(2 * time.Millisecond)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("req %d status = %d, want 200", i, rec.Code)
			}

			hdrID := rec.Header().Get(HeaderFWRequestID)
			parsed, err := uuid.Parse(hdrID)
			if err != nil {
				t.Fatalf("req %d %s = %q failed uuid.Parse: %v", i, HeaderFWRequestID, hdrID, err)
			}
			if ver := parsed[6] >> 4; ver != 7 {
				t.Fatalf("req %d UUID version = %d, want 7 (id=%q)", i, ver, hdrID)
			}
			if variant := parsed[8] >> 6; variant != 0b10 {
				t.Fatalf("req %d UUID variant = %02b, want 10 (id=%q)", i, variant, hdrID)
			}

			wantMeta := `name="fw-request-id" content="` + hdrID + `"`
			if !strings.Contains(rec.Body.String(), wantMeta) {
				t.Fatalf("req %d HTML missing %q", i, wantMeta)
			}

			if i > 0 {
				if prev.Compare(parsed) >= 0 {
					t.Fatalf("req %d UUID not strictly increasing: prev=%q curr=%q", i, prevStr, hdrID)
				}
				if prevStr >= hdrID {
					t.Fatalf("req %d UUID string not monotonically sortable: prev=%q curr=%q", i, prevStr, hdrID)
				}
			}
			prev = parsed
			prevStr = hdrID
		}
	})
}
