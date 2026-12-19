//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type bugfixStatusErr struct {
	code int
	msg  string
}

func (e bugfixStatusErr) Error() string   { return e.msg }
func (e bugfixStatusErr) HTTPStatus() int { return e.code }

func TestBugfixSSRNilAppAndWriterGuards(t *testing.T) {
	t.Run("nil_app_RenderToString_returns_FW_CONC_PANIC", func(t *testing.T) {
		var nilApp *App
		_, err := nilApp.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Fatalf("nilApp.RenderToString code got (%q, %v), want (%q, true) (err=%v)", code, ok, errcode.ConcPanic, err)
		}
	})

	t.Run("nil_app_RenderToStream_returns_FW_CONC_PANIC", func(t *testing.T) {
		var nilApp *App
		err := nilApp.RenderToStream(context.Background(), httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Fatalf("nilApp.RenderToStream code got (%q, %v), want (%q, true) (err=%v)", code, ok, errcode.ConcPanic, err)
		}
	})

	t.Run("nil_writer_RenderToStream_returns_FW_CONC_PANIC", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node {
			return h.P(h.T("ok"))
		})
		a := New(mux)
		err := a.RenderToStream(context.Background(), nil, httptest.NewRequest(http.MethodGet, "/", nil))
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Fatalf("RenderToStream(nil writer) code got (%q, %v), want (%q, true) (err=%v)", code, ok, errcode.ConcPanic, err)
		}
	})

	t.Run("nil_app_boot_and_document_slot_helpers_do_not_panic", func(t *testing.T) {
		var nilApp *App
		raw := nilApp.buildBootJSON(context.Background(), nil, http.StatusOK, nil, "en", "")
		var boot bootPayload
		if err := json.Unmarshal(raw, &boot); err != nil {
			t.Fatalf("nilApp.buildBootJSON unmarshal failed: %v", err)
		}
		if boot.Build != "" {
			t.Errorf("nilApp.buildBootJSON Build got %q, want empty", boot.Build)
		}
		slots := nilApp.buildDocumentSlots("en", "ltr", "", nil, "", "<p>ok</p>", raw, assetRefs{}, "", "")
		if slots.Lang != "en" {
			t.Errorf("nilApp.buildDocumentSlots Lang got %q, want %q", slots.Lang, "en")
		}
	})
}

func TestBugfixStreamSyncAwaitFailureStatus(t *testing.T) {
	cases := []struct {
		name       string
		node       func() h.Node
		wantStatus int
	}{
		{
			name: "plain_await_error_sets_500",
			node: func() h.Node {
				return &view.AwaitNode{
					Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
						return false, errors.New("sync-boom"), nil
					},
				}
			},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "custom_http_status_await_error_propagates",
			node: func() h.Node {
				return &view.AwaitNode{
					Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
						return false, bugfixStatusErr{code: http.StatusTeapot, msg: "teapot"}, nil
					},
				}
			},
			wantStatus: http.StatusTeapot,
		},
		{
			name: "wrapped_http_status_await_error_propagates",
			node: func() h.Node {
				return &view.AwaitNode{
					Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
						return false, fmt.Errorf("wrap: %w", bugfixStatusErr{code: http.StatusNotFound, msg: "missing"}), nil
					},
				}
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "await_error_inside_error_boundary_keeps_200",
			node: func() h.Node {
				return h.ErrorBoundary(
					func(error, func()) h.Node { return h.P(h.T("caught")) },
					func(context.Context) h.Node {
						return &view.AwaitNode{
							Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
								return false, errors.New("handled-boom"), nil
							},
						}
					},
				)
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "await_error_inside_portal_propagates_status",
			node: func() h.Node {
				return h.Div(
					h.Portal("#drawer", func(context.Context) h.Node {
						return &view.AwaitNode{
							Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
								return false, bugfixStatusErr{code: http.StatusBadGateway, msg: "portal-fail"}, nil
							},
						}
					}),
					PortalSlot("drawer"),
				)
			},
			wantStatus: http.StatusBadGateway,
		},
	}

	for _, tc := range cases {
		t.Run("stream_"+tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/test", func(context.Context, *router.Context) h.Node {
				return tc.node()
			})
			a := New(mux)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			status, err := a.renderToStreamWithOpts(context.Background(), rec, req, "", assetRefs{}, time.Second, false)
			if err != nil {
				t.Fatalf("renderToStreamWithOpts returned unexpected err: %v", err)
			}
			if status != tc.wantStatus {
				t.Errorf("returned status got %d, want %d", status, tc.wantStatus)
			}
			if rec.Code != tc.wantStatus {
				t.Errorf("HTTP response status got %d, want %d", rec.Code, tc.wantStatus)
			}
			wantBootStatus := fmt.Sprintf(`"status":%d`, tc.wantStatus)
			if !strings.Contains(rec.Body.String(), wantBootStatus) {
				t.Errorf("boot JSON missing %s in body: %s", wantBootStatus, rec.Body.String())
			}
		})

		t.Run("buffered_"+tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/test", func(context.Context, *router.Context) h.Node {
				return tc.node()
			})
			a := New(mux)
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/test", nil))
			if err != nil {
				t.Fatalf("RenderToString returned unexpected err: %v", err)
			}
			if res.Status != tc.wantStatus {
				t.Errorf("RenderToString status got %d, want %d", res.Status, tc.wantStatus)
			}
		})
	}
}

func TestBugfixInjectPersistScriptUnicodeCaseFold(t *testing.T) {
	cases := []struct {
		name      string
		htmlIn    string
		wantClose string
	}{
		{
			name:      "expanding_dotted_I_and_shrinking_kelvin_before_lowercase_body",
			htmlIn:    "<html><body><p>İstanbul 300K İİİİ</p></body></html>",
			wantClose: "</body>",
		},
		{
			name:      "only_expanding_U0130_before_uppercase_BODY",
			htmlIn:    "<html><body><p>İİİİİİ</p></BODY></html>",
			wantClose: "</BODY>",
		},
		{
			name:      "only_shrinking_U212A_before_mixed_case_BoDy",
			htmlIn:    "<html><body><p>KKKKKK</p></BoDy></html>",
			wantClose: "</BoDy>",
		},
		{
			name:      "multiple_body_close_tags_uses_last_occurrence",
			htmlIn:    "<html><body><p>İstanbul </body> text K</p></body></html>",
			wantClose: "</body>",
		},
		{
			name:      "no_body_close_appends_at_end",
			htmlIn:    "<p>İstanbul 300K</p>",
			wantClose: "",
		},
	}

	const scriptPrefix = `<script type="application/json" id="__fw_persist__">`
	const scriptSuffix = `</script>`

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bag := rx.NewPersistBag()
			bag.SetRaw("state", `{"text":"</script>&\u2028"}`)
			ctx := rx.WithPersistBag(context.Background(), bag)

			out := injectPersistScriptAtEnd(tc.htmlIn, ctx)
			if !utf8.ValidString(out) {
				t.Fatalf("injectPersistScriptAtEnd produced invalid UTF-8: %q", out)
			}

			scriptStart := strings.Index(out, scriptPrefix)
			if scriptStart < 0 {
				t.Fatalf("persist script missing from output: %q", out)
			}
			scriptEnd := strings.Index(out[scriptStart:], scriptSuffix)
			if scriptEnd < 0 {
				t.Fatalf("persist script closing tag missing from output: %q", out)
			}
			scriptEnd += scriptStart + len(scriptSuffix)

			// Removing the injected script must reconstruct the exact original HTML byte-for-byte.
			reconstructed := out[:scriptStart] + out[scriptEnd:]
			if reconstructed != tc.htmlIn {
				t.Errorf("reconstructed HTML got %q, want %q", reconstructed, tc.htmlIn)
			}

			if tc.wantClose == "" {
				if scriptEnd != len(out) {
					t.Errorf("expected script appended at end, got trailing %q", out[scriptEnd:])
				}
			} else {
				if !strings.HasPrefix(out[scriptEnd:], tc.wantClose) {
					t.Errorf("expected script immediately before %q, got suffix %q", tc.wantClose, out[scriptEnd:])
				}
				if strings.Contains(strings.ToLower(out[scriptEnd+len(tc.wantClose):]), "</body>") {
					t.Errorf("script was not inserted before the final closing body tag: %q", out)
				}
			}
		})
	}

	t.Run("RenderToString_end_to_end_with_unicode_and_persist_bag", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/unicode", func(ctx context.Context, _ *router.Context) h.Node {
			if bag, ok := rx.PersistBagFromContext(ctx); ok {
				bag.SetRaw("k", `{"ok":true}`)
			}
			return h.P(h.T("İstanbul 300K İİİİ"))
		})
		a := New(mux)
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/unicode", nil))
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if !utf8.ValidString(res.HTML) {
			t.Fatalf("RenderToString produced invalid UTF-8")
		}
		scriptIdx := strings.Index(res.HTML, scriptPrefix)
		bodyIdx := strings.LastIndex(res.HTML, "</body>")
		if scriptIdx < 0 || bodyIdx < 0 || scriptIdx >= bodyIdx {
			t.Fatalf("expected persist script before </body>, got scriptIdx=%d bodyIdx=%d", scriptIdx, bodyIdx)
		}
	})
}
