package fwerr

import (
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestExplainNilAndPlainErrors(t *testing.T) {
	if got := Explain(nil); got != "" {
		t.Fatalf("Explain(nil) = %q, want empty string", got)
	}
	if got := ExplainSnippet(nil, "a.go", 1, "x()"); got != "" {
		t.Fatalf("ExplainSnippet(nil, ...) = %q, want empty string", got)
	}

	plain := errors.New("something unexpected happened")
	got := Explain(plain)
	for _, want := range []string{
		"-- ERROR ",
		"something unexpected happened",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Explain(plain) missing %q:\n%s", want, got)
		}
	}
}

func TestExplainFrameworkErrors(t *testing.T) {
	// Recoverable framework error via errcode.New.
	recErr := errcode.New(errcode.RouterNotFound, "GET /missing matched no route", nil)
	gotRec := Explain(recErr)
	for _, want := range []string{
		"-- FW-ROUTER-NOT-FOUND (router, recoverable) ",
		"No route matched request path",
		"Details:\n  GET /missing matched no route",
		"How to fix:\n  Register mux.NotFound(...)",
	} {
		if !strings.Contains(gotRec, want) {
			t.Errorf("Explain(recoverable) missing %q:\n%s", want, gotRec)
		}
	}

	// Fatal framework error via fwerr.New.
	fatalErr := New(Code(errcode.RXCycle), "loop on count -> doubled -> count", nil)
	gotFatal := Explain(fatalErr)
	for _, want := range []string{
		"-- FW-RX-CYCLE (rx, fatal) ",
		"Reactive flush cycle limit exceeded",
		"Details:\n  loop on count -> doubled -> count",
		"How to fix:\n  Break the circular Signal.Set inside Effect",
	} {
		if !strings.Contains(gotFatal, want) {
			t.Errorf("Explain(fatal) missing %q:\n%s", want, gotFatal)
		}
	}

	// Custom registered error code.
	resetCustomForTest(t)
	if err := Register(Entry{
		Code:        "SHOP-OUT-OF-STOCK",
		Recoverable: true,
		Headline:    "Requested SKU has zero inventory",
		Fix:         "Restock inventory or offer a backorder option.",
	}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	gotCustom := Explain(New("SHOP-OUT-OF-STOCK", "sku=ABC-123", nil))
	for _, want := range []string{
		"-- SHOP-OUT-OF-STOCK (shop, recoverable) ",
		"Requested SKU has zero inventory",
		"Details:\n  sku=ABC-123",
		"How to fix:\n  Restock inventory or offer a backorder option.",
	} {
		if !strings.Contains(gotCustom, want) {
			t.Errorf("Explain(custom) missing %q:\n%s", want, gotCustom)
		}
	}

	// Unregistered code degrades gracefully.
	gotUnknown := Explain(customCoderErr{code: "EXT-MYSTERY", msg: "unknown failure"})
	for _, want := range []string{
		"-- EXT-MYSTERY (unregistered) ",
		"unknown failure",
	} {
		if !strings.Contains(gotUnknown, want) {
			t.Errorf("Explain(unregistered) missing %q:\n%s", want, gotUnknown)
		}
	}
}

func TestExplainSnippet(t *testing.T) {
	err := errcode.New(errcode.RXMemoWrite, "wrote count inside totalMemo", nil)
	src := "\tcount.Set(ctx, 1)"
	got := ExplainSnippet(err, "app/counter.go", 42, src)

	for _, want := range []string{
		"-- FW-RX-MEMO-WRITE (rx, fatal) ",
		"app/counter.go:42",
		"   |\n42 | \tcount.Set(ctx, 1)\n   | \t^^^^^^^^^^^^^^^^^",
		"Details:\n  wrote count inside totalMemo",
		"How to fix:\n  Memos must be pure derived computations",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ExplainSnippet() missing %q:\n%s", want, got)
		}
	}

	// Also verify ExplainSnippet works for non-FW errors and empty source line.
	plain := errors.New("boom")
	gotPlain := ExplainSnippet(plain, "main.go", 7, "")
	if !strings.Contains(gotPlain, "main.go:7") || !strings.Contains(gotPlain, "^^^") {
		t.Errorf("ExplainSnippet(plain, empty line) unexpected:\n%s", gotPlain)
	}
}
