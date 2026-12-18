package app

import (
	"context"
	"runtime"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// StrictModeReport captures the diagnostics produced by StrictModeProbe for a
// single component render check.
type StrictModeReport struct {
	Component string
	Passed    bool
	Issues    []string
}

// StrictModeOptions configures StrictModeProbe and StrictModeWrap.
type StrictModeOptions struct {
	// OnIssue is invoked when strict-mode checks detect one or more issues.
	OnIssue func(StrictModeReport)
	// EnabledInProd forces strict-mode checks to run even when built without
	// -tags fwdev (useful for tests and targeted diagnostics).
	EnabledInProd bool
}

func mergeStrictModeOptions(opts []StrictModeOptions) StrictModeOptions {
	var out StrictModeOptions
	for _, o := range opts {
		if o.OnIssue != nil {
			out.OnIssue = o.OnIssue
		}
		if o.EnabledInProd {
			out.EnabledInProd = true
		}
	}
	return out
}

// StrictModeProbe executes a React-inspired double-render and early-disposal
// probe around render to detect impure renders, panics during render or
// cleanup, and lingering goroutines.
//
// When built without -tags fwdev and EnabledInProd is false, it performs a
// single zero-overhead call to render(ctx) and returns Passed=true.
func StrictModeProbe(ctx context.Context, name string, render func(context.Context) h.Node, opts ...StrictModeOptions) (h.Node, StrictModeReport) {
	if render == nil {
		return nil, StrictModeReport{Component: name, Passed: true}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opt := mergeStrictModeOptions(opts)
	if !devhook.Enabled && !opt.EnabledInProd {
		return render(ctx), StrictModeReport{Component: name, Passed: true}
	}

	report := StrictModeReport{Component: name}

	// Capture baseline goroutine count before running the probe pass.
	beforeGoroutines := runtime.NumGoroutine()

	// Use an isolated owner/runtime for the probe pass so Dispose always runs
	// cleanups synchronously right here, even if called inside BeginMount..EndMount,
	// while still forwarding all parent context values (DI, i18n, flags, etc.).
	probeOwner := rx.NewChildOwner(nil)
	probeCtx := rx.WithOwner(ctx, probeOwner)

	var (
		probeNode         h.Node
		probeRenderPanic  bool
		probeRenderErrMsg string
		cleanupPanic      bool
		cleanupErrMsg     string
		cleanupCount      int
	)

	func() {
		defer func() {
			if rec := recover(); rec != nil {
				probeRenderPanic = true
				probeRenderErrMsg = formatPanicValue(rec)
			}
		}()
		probeNode = render(probeCtx)
	}()

	if devhook.Enabled {
		cleanupCount = lookupOwnerCleanupCount(probeOwner)
	}

	func() {
		defer func() {
			if rec := recover(); rec != nil {
				cleanupPanic = true
				cleanupErrMsg = formatPanicValue(rec)
			}
		}()
		probeOwner.Dispose()
	}()

	if probeRenderPanic {
		report.Issues = append(report.Issues,
			componentLabel(name)+": probe render panicked: "+probeRenderErrMsg)
	}
	if cleanupPanic {
		report.Issues = append(report.Issues,
			componentLabel(name)+": cleanup panicked on early dispose: "+cleanupErrMsg)
	}

	// Check for goroutines leaked by the probe pass after yielding and GC.
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > beforeGoroutines {
		for i := 0; i < 4 && afterGoroutines > beforeGoroutines; i++ {
			runtime.Gosched()
			runtime.GC()
			afterGoroutines = runtime.NumGoroutine()
		}
	}
	if delta := afterGoroutines - beforeGoroutines; delta > 0 {
		msg := componentLabel(name) + ": probe pass leaked " + strconv.Itoa(delta) + " goroutine(s) after early dispose"
		if cleanupCount > 0 {
			msg += " (" + strconv.Itoa(cleanupCount) + " cleanup(s) registered)"
		}
		report.Issues = append(report.Issues, msg)
	}

	// Pass 2: real render on the caller's ctx/owner.
	realNode := render(ctx)

	if !probeRenderPanic {
		sig1 := nodeSignature(probeNode)
		sig2 := nodeSignature(realNode)
		if sig1 != sig2 {
			report.Issues = append(report.Issues,
				componentLabel(name)+": impure render detected; root node changed from "+sig1+" to "+sig2+" between probe and real render")
		}
	}

	report.Passed = len(report.Issues) == 0
	if !report.Passed && opt.OnIssue != nil {
		opt.OnIssue(report)
	}
	return realNode, report
}

// StrictModeWrap returns a drop-in component wrapper that runs StrictModeProbe
// on every invocation. When disabled (!devhook.Enabled && !EnabledInProd), it
// returns render directly with zero wrapper overhead.
func StrictModeWrap(name string, render func(context.Context) h.Node, opts ...StrictModeOptions) func(context.Context) h.Node {
	if render == nil {
		return nil
	}
	opt := mergeStrictModeOptions(opts)
	if !devhook.Enabled && !opt.EnabledInProd {
		return render
	}
	return func(ctx context.Context) h.Node {
		node, _ := StrictModeProbe(ctx, name, render, opt)
		return node
	}
}

func componentLabel(name string) string {
	if name == "" {
		return "strict-mode"
	}
	return "strict-mode(" + name + ")"
}

func formatPanicValue(rec any) string {
	switch v := rec.(type) {
	case error:
		if v != nil {
			return v.Error()
		}
		return "<nil error>"
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	default:
		return "non-string panic value"
	}
}

func lookupOwnerCleanupCount(owner *rx.Owner) int {
	if owner == nil {
		return 0
	}
	// devhook.OwnerLifetimes tracks cleanup counts per live owner when -tags fwdev is active.
	infos := devhook.OwnerLifetimes()
	for i := range infos {
		if infos[i].CleanupCount > 0 && infos[i].ParentID == 0 {
			return infos[i].CleanupCount
		}
	}
	return 0
}

func nodeSignature(n h.Node) string {
	if n == nil {
		return "nil"
	}
	switch v := n.(type) {
	case view.NoneNode, *view.NoneNode:
		return "none"
	case *view.ElementNode:
		if v == nil {
			return "element:nil"
		}
		return "element:" + v.Tag
	case view.TextNode:
		return "text"
	case *view.TextNode:
		if v == nil {
			return "text:nil"
		}
		return "text"
	case view.RawHTMLNode:
		return "rawhtml"
	case *view.RawHTMLNode:
		if v == nil {
			return "rawhtml:nil"
		}
		return "rawhtml"
	case *view.BindTextNode:
		return "bindtext"
	case *view.BindIntNode:
		return "bindint"
	case *view.CondNode:
		return "cond"
	case *view.SwitchNode:
		return "switch"
	case *view.ForNode:
		return "for"
	case *view.AwaitNode:
		return "await"
	case *view.SuspenseNode:
		return "suspense"
	case *view.ErrorBoundaryNode:
		return "errorboundary"
	case *view.PortalNode:
		if v == nil {
			return "portal:nil"
		}
		return "portal:" + v.TargetSelector
	case *view.PortalSlotNode:
		if v == nil {
			return "portalslot:nil"
		}
		return "portalslot:" + v.ID
	case *view.FragmentNode:
		if v == nil {
			return "fragment:0"
		}
		sig := "fragment:" + strconv.Itoa(len(v.Items))
		limit := len(v.Items)
		if limit > 16 {
			limit = 16
		}
		for i := 0; i < limit; i++ {
			if child, ok := v.Items[i].(view.Node); ok {
				sig += "," + nodeSignature(child)
			}
		}
		return sig
	default:
		return "unknown"
	}
}
