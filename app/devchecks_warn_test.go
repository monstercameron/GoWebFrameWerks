//go:build !production && !fwdev && (!js || !wasm)

package app

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestServerStartupWarnsWhenDevChecksAreOn(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = ListenAndServeContext(ctx, "127.0.0.1:0", http.NotFoundHandler())

	if !warnDevChecks {
		t.Fatal("warnDevChecks is false in a build without -tags=production")
	}
	if !strings.Contains(buf.String(), "development checks are enabled") || !strings.Contains(buf.String(), "-tags=production") {
		t.Errorf("startup log %q does not warn about development checks", buf.String())
	}
}
