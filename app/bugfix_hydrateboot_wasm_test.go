//go:build js && wasm

package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type bugfixHydrateBootJSONCodec struct{}

func (bugfixHydrateBootJSONCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (bugfixHydrateBootJSONCodec) Unmarshal(data []byte, dst any) error {
	return json.Unmarshal(data, dst)
}

type bugfixHydrateBootData struct {
	Name string `json:"name"`
}

// bugfixHydrateBootMount mounts "/" with the given loaders payload and returns
// how many times the loader ran and the text the page rendered.
func bugfixHydrateBootMount(t *testing.T, loadersJSON string, opts ...Option) (int, string) {
	t.Helper()
	env := installFakeBrowserDOM(t)
	bootScript := env.newNode(1, "script", "").setAttr("id", "__fw_boot")
	bootScript.appendChild(env.newNode(3, "", `{"v":1,"route":{"pattern":"/","path":"/","status":200,"loaders":`+loadersJSON+`}}`))
	env.body.appendChild(bootScript)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "app")
	env.body.appendChild(rootEl)

	runs := 0
	seen := ""
	mux := router.New()
	mux.Handle("/", router.Loaded(
		func(context.Context, *router.Context) (bugfixHydrateBootData, error) {
			runs++
			return bugfixHydrateBootData{Name: "client"}, nil
		},
		func(_ context.Context, _ *router.Context, d rx.Read[bugfixHydrateBootData]) h.Node {
			seen = d.Peek().Name
			return h.Div(h.ID("out"), h.T(seen))
		},
	))

	mounted := make(chan struct{})
	opts = append(opts, WithOnMount(func(context.Context) { close(mounted) }))
	a := New(mux, opts...)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- a.MountContext(ctx, "#app") }()
	<-mounted
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("MountContext = %v, want nil", err)
	}
	return runs, seen
}

func TestBugfixHydrateBootRouteLoaderReuse(t *testing.T) {
	const key = "route:/:/"
	tests := []struct {
		name     string
		loaders  string
		opts     []Option
		wantRuns int
		wantText string
	}{
		{"codec_reuses_server_data", `{"` + key + `":{"name":"server"}}`, []Option{WithBootCodec(bugfixHydrateBootJSONCodec{})}, 0, "server"},
		{"undecodable_payload_falls_back_to_loader", `{"` + key + `":{"name":42}}`, []Option{WithBootCodec(bugfixHydrateBootJSONCodec{})}, 1, "client"},
		{"no_codec_runs_loader", `{"` + key + `":{"name":"server"}}`, nil, 1, "client"},
		{"missing_key_runs_loader", `{}`, []Option{WithBootCodec(bugfixHydrateBootJSONCodec{})}, 1, "client"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runs, text := bugfixHydrateBootMount(t, tc.loaders, tc.opts...)
			if runs != tc.wantRuns {
				t.Errorf("loader runs = %d, want %d", runs, tc.wantRuns)
			}
			if text != tc.wantText {
				t.Errorf("rendered text = %q, want %q", text, tc.wantText)
			}
		})
	}
}
