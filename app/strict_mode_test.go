package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestStrictModePureComponentPasses(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var (
		calls    int
		cleanups int
		onIssue  bool
	)
	node, report := StrictModeProbe(ctx, "PureCard", func(c context.Context) h.Node {
		calls++
		rx.OnCleanup(c, func() {
			cleanups++
		})
		return h.Div(h.T("hello"))
	}, StrictModeOptions{
		EnabledInProd: true,
		OnIssue: func(StrictModeReport) {
			onIssue = true
		},
	})

	if node == nil {
		t.Fatal("expected non-nil node from StrictModeProbe")
	}
	if calls != 2 {
		t.Fatalf("render calls = %d, want 2 (probe + real)", calls)
	}
	if cleanups != 1 {
		t.Fatalf("probe cleanups executed = %d, want 1", cleanups)
	}
	if !report.Passed {
		t.Fatalf("expected Passed=true, got issues: %v", report.Issues)
	}
	if report.Component != "PureCard" {
		t.Fatalf("report.Component = %q, want %q", report.Component, "PureCard")
	}
	if onIssue {
		t.Fatal("OnIssue should not be invoked for a pure component")
	}
}

func TestStrictModeImpureRootChangeFails(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var (
		pass       int
		reported   StrictModeReport
		issueCount int
	)
	node, report := StrictModeProbe(ctx, "ImpureRoot", func(context.Context) h.Node {
		pass++
		if pass == 1 {
			return h.Div(h.T("first"))
		}
		return h.Span(h.T("second"))
	}, StrictModeOptions{
		EnabledInProd: true,
		OnIssue: func(r StrictModeReport) {
			issueCount++
			reported = r
		},
	})

	if node == nil {
		t.Fatal("expected real pass node to be returned")
	}
	if report.Passed {
		t.Fatal("expected Passed=false for impure render changing root tag")
	}
	if issueCount != 1 || reported.Passed {
		t.Fatalf("expected OnIssue called once with failing report, got count=%d report=%+v", issueCount, reported)
	}
	joined := strings.Join(report.Issues, "; ")
	if !strings.Contains(joined, "impure render") || !strings.Contains(joined, "element:div") || !strings.Contains(joined, "element:span") {
		t.Fatalf("unexpected issues: %v", report.Issues)
	}
}

func TestStrictModeImpureFragmentChildChangeFails(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var pass int
	_, report := StrictModeProbe(ctx, "ImpureFragment", func(context.Context) h.Node {
		pass++
		if pass == 1 {
			return h.Fragment(h.Div())
		}
		return h.Fragment(h.Span())
	}, StrictModeOptions{EnabledInProd: true})

	if report.Passed {
		t.Fatal("expected Passed=false when fragment child tag changes between passes")
	}
}

func TestStrictModeCleanupPanicOnEarlyDisposeFails(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer func() {
		defer func() { _ = recover() }()
		owner.Dispose()
	}()

	var (
		calls    int
		reported StrictModeReport
	)
	node, report := StrictModeProbe(ctx, "BadCleanup", func(c context.Context) h.Node {
		calls++
		rx.OnCleanup(c, func() {
			panic("boom cleanup")
		})
		return h.Div(h.T("ok"))
	}, StrictModeOptions{
		EnabledInProd: true,
		OnIssue: func(r StrictModeReport) {
			reported = r
		},
	})

	if node == nil {
		t.Fatal("expected real render node even after probe cleanup panic")
	}
	if calls != 2 {
		t.Fatalf("render calls = %d, want 2", calls)
	}
	if report.Passed || reported.Passed {
		t.Fatal("expected Passed=false on cleanup panic")
	}
	joined := strings.Join(report.Issues, "; ")
	if !strings.Contains(joined, "cleanup panicked on early dispose") || !strings.Contains(joined, "boom cleanup") {
		t.Fatalf("unexpected issues: %v", report.Issues)
	}
}

func TestStrictModeProbeRenderPanicFails(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var pass int
	node, report := StrictModeProbe(ctx, "FlakyRender", func(context.Context) h.Node {
		pass++
		if pass == 1 {
			panic("first pass failed")
		}
		return h.Div(h.T("recovered"))
	}, StrictModeOptions{EnabledInProd: true})

	if node == nil {
		t.Fatal("expected pass 2 node to be returned")
	}
	if report.Passed {
		t.Fatal("expected Passed=false when probe render panicked")
	}
	joined := strings.Join(report.Issues, "; ")
	if !strings.Contains(joined, "probe render panicked") || !strings.Contains(joined, "first pass failed") {
		t.Fatalf("unexpected issues: %v", report.Issues)
	}
}

func TestStrictModeGoroutineLeakDetected(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	stop := make(chan struct{})
	defer close(stop)
	const leakedCount = 4
	started := make(chan struct{}, leakedCount)

	var pass int
	_, report := StrictModeProbe(ctx, "LeakyComp", func(context.Context) h.Node {
		pass++
		if pass == 1 {
			for i := 0; i < leakedCount; i++ {
				go func() {
					started <- struct{}{}
					<-stop
				}()
			}
			for i := 0; i < leakedCount; i++ {
				<-started
			}
		}
		return h.Div(h.T("leaky"))
	}, StrictModeOptions{EnabledInProd: true})

	if report.Passed {
		t.Fatal("expected Passed=false for leaked goroutine on probe pass")
	}
	joined := strings.Join(report.Issues, "; ")
	if !strings.Contains(joined, "leaked") || !strings.Contains(joined, "goroutine") {
		t.Fatalf("unexpected issues: %v", report.Issues)
	}
}

func TestStrictModePreservesContextValues(t *testing.T) {
	key := rx.NewKey[string]()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx = rx.Provide(ctx, key, "expected-value")

	var seen []string
	_, report := StrictModeProbe(ctx, "DIUser", func(c context.Context) h.Node {
		v, ok := rx.Use(c, key)
		if !ok {
			seen = append(seen, "<missing>")
		} else {
			seen = append(seen, v)
		}
		return h.Div()
	}, StrictModeOptions{EnabledInProd: true})

	if !report.Passed {
		t.Fatalf("unexpected issues: %v", report.Issues)
	}
	if len(seen) != 2 || seen[0] != "expected-value" || seen[1] != "expected-value" {
		t.Fatalf("DI values seen = %v, want [expected-value expected-value]", seen)
	}
}

func TestStrictModePassthroughOrDevAutoEnable(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var calls int
	comp := func(context.Context) h.Node {
		calls++
		return h.Div(h.T("x"))
	}

	wrapped := StrictModeWrap("AutoComp", comp)
	node := wrapped(ctx)
	if node == nil {
		t.Fatal("expected non-nil node")
	}

	if devhook.Enabled {
		if calls != 2 {
			t.Fatalf("with -tags fwdev, StrictModeWrap calls = %d, want 2", calls)
		}
	} else {
		if calls != 1 {
			t.Fatalf("without -tags fwdev, StrictModeWrap calls = %d, want 1 (zero-overhead passthrough)", calls)
		}
	}
}

func TestStrictModeWrapReportsIssue(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var (
		pass     int
		reported StrictModeReport
	)
	wrapped := StrictModeWrap("WrappedImpure", func(context.Context) h.Node {
		pass++
		if pass == 1 {
			return h.Section()
		}
		return h.Article()
	}, StrictModeOptions{
		EnabledInProd: true,
		OnIssue: func(r StrictModeReport) {
			reported = r
		},
	})

	if wrapped(ctx) == nil {
		t.Fatal("expected non-nil node from wrapped component")
	}
	if reported.Component != "WrappedImpure" || reported.Passed || len(reported.Issues) == 0 {
		t.Fatalf("unexpected reported result: %+v", reported)
	}
}
