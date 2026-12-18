//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestRenderNodeSSREmitsEndOfStreamPersistScript(t *testing.T) {
	// Empty / absent bag emits no __fw_persist__ script.
	emptyHTML := RenderNodeSSR(context.Background(), h.Div(h.T("plain")), nil, nil, nil)
	if strings.Contains(emptyHTML, "__fw_persist__") {
		t.Fatalf("unexpected __fw_persist__ without bag: %s", emptyHTML)
	}
	emptyBagCtx := rx.WithPersistBag(context.Background(), rx.NewPersistBag())
	emptyHTML2 := RenderNodeSSR(emptyBagCtx, h.Div(h.T("plain")), nil, nil, nil)
	if strings.Contains(emptyHTML2, "__fw_persist__") {
		t.Fatalf("unexpected __fw_persist__ for empty bag: %s", emptyHTML2)
	}

	// Non-empty bag emits escaped __fw_persist__ at the very END of output.
	bag := rx.NewPersistBag()
	ctx := rx.WithPersistBag(context.Background(), bag)
	xss := `</script><script>alert("xss")</script>&`
	val, hit, err := rx.PersistString(ctx, "payload", func() (string, error) {
		return xss, nil
	})
	if err != nil || hit || val != xss {
		t.Fatalf("PersistString failed: val=%q hit=%v err=%v", val, hit, err)
	}

	out := RenderNodeSSR(ctx, h.Main(h.T("UI FIRST")), nil, nil, nil)
	uiIdx := strings.Index(out, "UI FIRST")
	scriptIdx := strings.Index(out, `<script type="application/json" id="__fw_persist__">`)
	if uiIdx < 0 || scriptIdx < 0 || scriptIdx <= uiIdx {
		t.Fatalf("expected __fw_persist__ after UI HTML, got: %s", out)
	}
	if !strings.HasSuffix(out, "</script>") {
		t.Fatalf("expected __fw_persist__ at end of output, got: %s", out)
	}

	const prefix = `<script type="application/json" id="__fw_persist__">`
	rawJSON := strings.TrimSuffix(out[scriptIdx+len(prefix):], "</script>")
	if strings.Contains(strings.ToLower(rawJSON), "</script") || strings.ContainsAny(rawJSON, "<>&") {
		t.Fatalf("unescaped HTML sequence in __fw_persist__: %s", rawJSON)
	}

	// Must parse cleanly via both encoding/json and rx.PersistBag.DecodeWire.
	var decodedMap map[string]string
	if err := json.Unmarshal([]byte(rawJSON), &decodedMap); err != nil {
		t.Fatalf("json.Unmarshal __fw_persist__: %v", err)
	}
	if decodedMap["payload"] != xss {
		t.Fatalf("json decoded payload = %q, want %q", decodedMap["payload"], xss)
	}

	hydrateBag := rx.NewPersistBag()
	if err := hydrateBag.DecodeWire(rawJSON); err != nil {
		t.Fatalf("DecodeWire __fw_persist__: %v", err)
	}
	hydrateCtx := rx.WithPersistBag(context.Background(), hydrateBag)
	got, hit2, err := rx.PersistString(hydrateCtx, "payload", func() (string, error) {
		t.Fatal("load() must not be called on hydrate cache hit")
		return "", nil
	})
	if err != nil || !hit2 || got != xss {
		t.Fatalf("hydrate PersistString: val=%q hit=%v err=%v", got, hit2, err)
	}
}

func TestAppRenderToStringEndOfStreamPersistAndStaticAttr(t *testing.T) {
	mux := router.New()
	mux.Handle("/resume", func(ctx context.Context, _ *router.Context) h.Node {
		user, _, err := rx.PersistString(ctx, "user", func() (string, error) {
			return "Ada Lovelace", nil
		})
		if err != nil {
			t.Fatalf("PersistString during SSR: %v", err)
		}
		return h.Main(
			h.Static(h.Article(h.P(h.T("Static Hero")))),
			h.P(h.StaticAttr(), h.T(user)),
		)
	})
	a := New(mux)

	req := httptest.NewRequest(http.MethodGet, "/resume", nil)
	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	if !strings.Contains(res.HTML, `data-fw-static="1"`) {
		t.Fatalf("expected data-fw-static=\"1\" in SSR HTML: %s", res.HTML)
	}
	bootIdx := strings.Index(res.HTML, `id="__fw_boot"`)
	persistIdx := strings.Index(res.HTML, `<script type="application/json" id="__fw_persist__">`)
	bodyEndIdx := strings.LastIndex(res.HTML, "</body>")
	if bootIdx < 0 || persistIdx < 0 || bodyEndIdx < 0 {
		t.Fatalf("missing expected scripts or </body> in SSR HTML: %s", res.HTML)
	}
	if !(bootIdx < persistIdx && persistIdx < bodyEndIdx) {
		t.Fatalf("expected __fw_persist__ after __fw_boot and before </body> (boot=%d persist=%d bodyEnd=%d)", bootIdx, persistIdx, bodyEndIdx)
	}
	if !strings.Contains(res.HTML[persistIdx:bodyEndIdx], `"user":"Ada Lovelace"`) {
		t.Fatalf("expected persisted user entry in __fw_persist__, got: %s", res.HTML[persistIdx:bodyEndIdx])
	}
}
