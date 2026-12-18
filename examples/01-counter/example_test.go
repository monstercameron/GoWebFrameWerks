//go:build !js || !wasm

package counter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSSRRender(t *testing.T) {
	a := NewApp()
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString failed: %v", err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.Status, http.StatusOK)
	}

	wantHTML := []string{
		"Minimal Counter",
		`id="count"`,
		`id="doubled"`,
		`id="inc"`,
		`id="dec"`,
		`id="reset"`,
		">0<",
	}
	for _, sub := range wantHTML {
		if !strings.Contains(res.HTML, sub) {
			t.Errorf("HTML missing %q", sub)
		}
	}

	if !strings.Contains(res.CSS, ":hover") {
		t.Errorf("CSS missing :hover rule; got %q", res.CSS)
	}
}

func TestCounterReactive(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	st := NewState(ctx)

	check := func(wantCount, wantDoubled int) {
		t.Helper()
		if got := st.Count.Peek(); got != wantCount {
			t.Fatalf("Count.Peek() = %d, want %d", got, wantCount)
		}
		if got := st.Doubled.Peek(); got != wantDoubled {
			t.Fatalf("Doubled.Peek() = %d, want %d", got, wantDoubled)
		}
	}

	check(0, 0)

	st.Inc()
	check(1, 2)

	st.Inc()
	check(2, 4)

	st.Dec()
	check(1, 2)

	st.Reset()
	check(0, 0)
}

func TestClientWasmDeps(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "./client")
	cmd.Env = append(os.Environ(),
		"GOOS=js",
		"GOARCH=wasm",
		"GOEXPERIMENT=nojsonv2",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./client failed: %v\n%s", err, out)
	}

	banned := []string{
		"reflect",
		"net/http",
		"encoding/json",
		"encoding/json/v2",
		"fmt",
		"regexp",
		"github.com/monstercameron/GoWebFrameWerks/rpc",
		"github.com/monstercameron/GoWebFrameWerks/parallel",
	}
	deps := make(map[string]struct{})
	for line := range strings.SplitSeq(string(out), "\n") {
		pkg := strings.TrimSpace(line)
		if pkg != "" {
			deps[pkg] = struct{}{}
		}
	}
	for _, pkg := range banned {
		if _, found := deps[pkg]; found {
			t.Errorf("client Wasm binary unexpectedly depends on %q", pkg)
		}
	}
}

func BenchmarkCounterUpdate(b *testing.B) {
	b.ReportAllocs()
	ctx, owner := rx.NewRootContext(context.Background())
	b.Cleanup(owner.Dispose)

	st := NewState(ctx)
	b.ResetTimer()
	for b.Loop() {
		st.Inc()
		_ = st.Doubled.Peek()
	}
}
