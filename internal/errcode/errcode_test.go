package errcode

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func allDeclaredCodes() []Code {
	return []Code{
		RXCycle, RXStaleTrack, RXMemoWrite, RXDupKey, RXNoOwner,
		RXPersistNilCodec, RXPersistNilLoader, RXPersistNilBag, RXPersistWire,
		ParallelNoPool, ParallelDupTask, ParallelWorkerDied, ParallelCOIRequired, ParallelFallback, ParallelFallbackAlias, ParallelNoCodec,
		AppMaintenance, PerfHeapBudget, DBInvalidArgument, ColumnCapacity,
		HydrateMismatch, HydrateVersionSkew, HydrateBootCorrupt, HydrateMissingRoot,
		AppBlockingHandler, AppInvalidConfig, AppCSPSource,
		SSRHeadersFlushed, SSRHeadFlushed, SSRStreamErr,
		ForUnstringableKey, IFrameInvalid,
		RouterConflict, RouterRedirectLoop, RouterHashWithSSR, RouterNotFound, RouterLoaderEncode,
		RPCUnregistered, RPCDupName, RPCInvalidName, RPCActionInSSR, RPCCSRF,
		RPCTooLarge, RPCTimeout, RPCBadRequest, RPCInternal, RPCFormBusy,
		RPCUnauthorized, RPCNotFound, RPCRateLimited, RPCUnavailable,
		SecUnsafeURL, SecUnsafeAttr, SecCSPViolation, SecRawCSSEscape,
		CSSClassCollision, CSSBadDecl,
		DevtoolsUnavailable, DevtoolsBreakConfig, DevtoolsBreakCondition,
		ImageManifest, ImageSource, ImageEncoder, ImageVariant,
		BuildType, BuildFailed, DevServer, BuildIslands, BuildTinyGoScheduler, ExportCollision, CheckVersion, CheckProvider, CheckBinding, CheckDeploy, MCPAmbiguousTarget, MCPASTVerify, MCPA11y, MCPStyles, MCPScreenshotUnsupported, MCPEmulate, MCPPageLost, VetGlobalSignal, VetEffectSSR, VetCSPWildcard, VetBranchContext, VetDevtoolsTest,
		ConcPanic, ConcLeak, RuntimeExit,
		ReplayDecode, ReplayDiverged, ReplayRun,
		ContentFrontmatter,
		ValidatePattern,
		TWInvalidToken,
		WorkersClosed,
		WorkersUnsupported,
		WorkersInvalidURL,
		WorkersError,
		CDPConnect, CDPTimeout, CDPClosed, CDPProtocol, CDPTooLarge, CDPUnsupported,
		BrowserNotFound, BrowserLaunch, BrowserLimit, BrowserConnectTimeout, BrowserUnknown, BrowserNotManaged, BrowserCleanup,
		TelemetryWaitTimeout, TelemetryWaitInvalid, TelemetrySelectorNotFound,
		NetFaultInvalid, NetFaultNoSocket, PerfRecord,
		DebugDlvMissing, DebugStart, DebugTarget, DebugLimit, DebugUnknown, DebugBreakpoint, DebugRunning, DebugExited, DebugTimeout, DebugRPC, DebugEvalRefused, DebugVSCode,
	}
}

func isValidCodeFormat(c Code) bool {
	s := string(c)
	if !strings.HasPrefix(s, "FW-") {
		return false
	}
	rest := strings.TrimPrefix(s, "FW-")
	parts := strings.SplitN(rest, "-", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-') {
			return false
		}
	}
	return true
}

func TestCatalogCompletenessAndFormat(t *testing.T) {
	all := All()
	declared := allDeclaredCodes()
	if len(all) != len(declared) {
		t.Fatalf("All() returned %d specs, want %d declared constants", len(all), len(declared))
	}

	seen := make(map[Code]bool, len(all))
	for _, spec := range all {
		if seen[spec.Code] {
			t.Errorf("duplicate code in All(): %q", spec.Code)
		}
		seen[spec.Code] = true
		if !isValidCodeFormat(spec.Code) {
			t.Errorf("code %q does not match FW-<FAMILY>-<NAME> uppercase format", spec.Code)
		}
		if spec.Family == "" {
			t.Errorf("code %q has empty Family", spec.Code)
		}
		if spec.Headline == "" {
			t.Errorf("code %q has empty Headline", spec.Code)
		}
		if spec.Remediation == "" {
			t.Errorf("code %q has empty Remediation", spec.Code)
		}
		switch spec.ModeBehavior {
		case "always-error", "always-panic", "dev-panic-prod-skip", "fatal-exit":
		default:
			t.Errorf("code %q has invalid ModeBehavior %q", spec.Code, spec.ModeBehavior)
		}
		got, ok := Lookup(spec.Code)
		if !ok || got.Code != spec.Code {
			t.Errorf("Lookup(%q) = (%+v, %v), want found", spec.Code, got, ok)
		}
	}

	for _, c := range declared {
		if !seen[c] {
			t.Errorf("declared constant %q missing from All()", c)
		}
	}

	// Verify All() returns a defensive copy.
	all[0].Headline = "mutated"
	if orig, _ := Lookup(all[0].Code); orig.Headline == "mutated" {
		t.Errorf("All() shared backing slice with catalog")
	}
}

func TestLookupUnknown(t *testing.T) {
	if _, ok := Lookup(Code("FW-UNKNOWN-CODE")); ok {
		t.Errorf("Lookup(unknown) = true, want false")
	}
}

func TestErrorMethodsAndCodeOf(t *testing.T) {
	cause := errors.New("root cause")

	t.Run("new_with_message", func(t *testing.T) {
		err := New(RXCycle, "flush loop", cause)
		if got, want := err.Error(), "[FW-RX-CYCLE] flush loop"; got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
		if !errors.Is(err, cause) {
			t.Errorf("errors.Is(err, cause) = false, want true")
		}
		if code, ok := CodeOf(err); !ok || code != RXCycle {
			t.Errorf("CodeOf(err) = (%q, %v), want (%q, true)", code, ok, RXCycle)
		}
	})

	t.Run("new_empty_message_uses_headline", func(t *testing.T) {
		err := New(SecUnsafeURL, "", nil)
		spec, _ := Lookup(SecUnsafeURL)
		want := "[FW-SEC-UNSAFE-URL] " + spec.Headline
		wantHint := spec.Remediation
		if errcodeCatalogStripped {
			// js/wasm production: New keeps the empty message and no hint.
			want = "[FW-SEC-UNSAFE-URL]"
			wantHint = ""
		}
		if got := err.Error(); got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
		if err.Hint != wantHint {
			t.Errorf("Hint = %q, want %q", err.Hint, wantHint)
		}
	})

	t.Run("new_unknown_code_empty_message", func(t *testing.T) {
		err := New(Code("FW-CUSTOM-TEST"), "", nil)
		if got, want := err.Error(), "[FW-CUSTOM-TEST]"; got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})

	t.Run("nil_error_receiver", func(t *testing.T) {
		var nilErr *Error
		if got := nilErr.Error(); got != "" {
			t.Errorf("nil.Error() = %q, want empty", got)
		}
		if got := nilErr.Unwrap(); got != nil {
			t.Errorf("nil.Unwrap() = %v, want nil", got)
		}
		if code, ok := CodeOf(nilErr); ok || code != "" {
			t.Errorf("CodeOf(typed nil) = (%q, %v), want (\"\", false)", code, ok)
		}
	})

	t.Run("wrapped_and_non_errcode", func(t *testing.T) {
		wrapped := fmt.Errorf("outer: %w", New(RPCTimeout, "timed out", nil))
		if code, ok := CodeOf(wrapped); !ok || code != RPCTimeout {
			t.Errorf("CodeOf(wrapped) = (%q, %v), want (%q, true)", code, ok, RPCTimeout)
		}
		if code, ok := CodeOf(nil); ok || code != "" {
			t.Errorf("CodeOf(nil) = (%q, %v), want (\"\", false)", code, ok)
		}
		if code, ok := CodeOf(errors.New("plain")); ok || code != "" {
			t.Errorf("CodeOf(plain) = (%q, %v), want (\"\", false)", code, ok)
		}
	})
}
