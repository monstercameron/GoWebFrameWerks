//go:build !js || !wasm

package interop

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestValidateCustomElementTag(t *testing.T) {
	valid := []string{
		"my-widget",
		"fw-counter-2",
		"x-a",
		"app-user.card_v1",
		"a-b-c",
	}
	for _, tag := range valid {
		if err := ValidateCustomElementTag(tag); err != nil {
			t.Errorf("ValidateCustomElementTag(%q) unexpected error: %v", tag, err)
		}
	}

	invalid := []string{
		"",
		"div",
		"widget",
		"-leading-dash",
		"1-digit-start",
		"My-Widget",
		"my-Widget",
		"my widget",
		"my-widget!",
		"my<script>",
		"annotation-xml",
		"color-profile",
		"font-face",
		"font-face-src",
		"font-face-uri",
		"font-face-format",
		"font-face-name",
		"missing-glyph",
	}
	for _, tag := range invalid {
		if err := ValidateCustomElementTag(tag); err == nil {
			t.Errorf("ValidateCustomElementTag(%q) expected error, got nil", tag)
		}
	}
}

func TestDefineCustomElementValidationAndDuplicate(t *testing.T) {
	noop := func(context.Context, any, func(string) rx.Read[string]) func() { return nil }

	if err := DefineCustomElement("invalidtag", CustomElementOptions{}, noop); err == nil {
		t.Fatal("expected error for invalid tag")
	}
	if err := DefineCustomElement("fw-nil-mount", CustomElementOptions{}, nil); err == nil {
		t.Fatal("expected error for nil mount")
	}
	if err := DefineCustomElement("fw-bad-shadow", CustomElementOptions{ShadowDOM: true, ShadowMode: "secret"}, noop); err == nil {
		t.Fatal("expected error for invalid ShadowMode")
	}

	tag := uniqueCustomElementTag("fw-dup-check")
	if err := DefineCustomElement(tag, CustomElementOptions{
		ObservedAttributes: []string{"Label", "label", " ", "count"},
		ShadowDOM:          true,
	}, noop); err != nil {
		t.Fatalf("first DefineCustomElement failed: %v", err)
	}
	if err := DefineCustomElement(tag, CustomElementOptions{}, noop); err == nil {
		t.Fatal("expected error for duplicate DefineCustomElement")
	}

	def, ok := lookupCustomElement(tag)
	if !ok {
		t.Fatalf("expected %q in registry", tag)
	}
	if def.opts.ShadowMode != "open" {
		t.Fatalf("ShadowMode = %q, want open", def.opts.ShadowMode)
	}
	if len(def.opts.ObservedAttributes) != 2 || def.opts.ObservedAttributes[0] != "label" || def.opts.ObservedAttributes[1] != "count" {
		t.Fatalf("ObservedAttributes = %v, want [label count]", def.opts.ObservedAttributes)
	}
}

func TestMountCustomElementReactiveAttrsAndCleanup(t *testing.T) {
	tag := uniqueCustomElementTag("fw-reactive-card")
	var (
		mu          sync.Mutex
		seenLabels  []string
		seenHosts   int
		ownerClean  int
		mountClean  int
		ctxCanceled bool
	)

	err := DefineCustomElement(tag, CustomElementOptions{
		ObservedAttributes: []string{"label", "theme"},
		ShadowDOM:          true,
		ShadowMode:         "closed",
	}, func(ctx context.Context, host any, attrs func(name string) rx.Read[string]) func() {
		mu.Lock()
		if host != nil {
			seenHosts++
		}
		mu.Unlock()

		label := attrs("label")
		if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
			owner.OnCleanup(func() {
				mu.Lock()
				ownerClean++
				mu.Unlock()
			})
		}

		rx.WatchSync(ctx, func(tr *rx.Track) {
			v := label.Get(tr)
			mu.Lock()
			seenLabels = append(seenLabels, v)
			mu.Unlock()
		})

		return func() {
			mu.Lock()
			mountClean++
			ctxCanceled = ctx.Err() != nil
			mu.Unlock()
		}
	})
	if err != nil {
		t.Fatalf("DefineCustomElement failed: %v", err)
	}

	if _, err := MountCustomElementForTest("fw-not-defined", nil); err == nil {
		t.Fatal("expected error mounting undefined tag")
	}

	el, err := MountCustomElementForTest(tag, map[string]string{
		"Label": "initial",
		"theme": "dark",
	})
	if err != nil {
		t.Fatalf("MountCustomElementForTest failed: %v", err)
	}
	if el.ShadowMode != "closed" || !el.ShadowDOM {
		t.Fatalf("shadow config = (%v, %q), want (true, closed)", el.ShadowDOM, el.ShadowMode)
	}
	if el.Attr("label") != "initial" || el.Attr("theme") != "dark" {
		t.Fatalf("initial attrs = (%q, %q), want (initial, dark)", el.Attr("label"), el.Attr("theme"))
	}

	el.SetAttr("label", "updated")
	el.SetAttr("LABEL", "final")
	if el.Attr("label") != "final" {
		t.Fatalf("Attr(label) = %q, want final", el.Attr("label"))
	}

	el.Disconnect()
	// Disconnect must be idempotent.
	el.Disconnect()
	// Updates after disconnect must not fire subscribers.
	el.SetAttr("label", "after-disconnect")

	mu.Lock()
	defer mu.Unlock()
	if seenHosts != 1 {
		t.Fatalf("seenHosts = %d, want 1", seenHosts)
	}
	wantLabels := []string{"initial", "updated", "final"}
	if len(seenLabels) != len(wantLabels) {
		t.Fatalf("seenLabels = %v, want %v", seenLabels, wantLabels)
	}
	for i := range wantLabels {
		if seenLabels[i] != wantLabels[i] {
			t.Fatalf("seenLabels[%d] = %q, want %q", i, seenLabels[i], wantLabels[i])
		}
	}
	if ownerClean != 1 {
		t.Fatalf("ownerClean = %d, want 1", ownerClean)
	}
	if mountClean != 1 {
		t.Fatalf("mountClean = %d, want 1", mountClean)
	}
	if !ctxCanceled {
		t.Fatal("expected context to be canceled before mount cleanup")
	}
	if !el.Owner().Disposed() {
		t.Fatal("expected owner to be disposed")
	}
}

func TestCustomElementMountPanicContained(t *testing.T) {
	tag := uniqueCustomElementTag("fw-panic-ce")
	if err := DefineCustomElement(tag, CustomElementOptions{}, func(context.Context, any, func(string) rx.Read[string]) func() {
		panic("boom")
	}); err != nil {
		t.Fatalf("DefineCustomElement failed: %v", err)
	}

	el, err := MountCustomElementForTest(tag, nil)
	if err != nil {
		t.Fatalf("MountCustomElementForTest panicked or errored: %v", err)
	}
	el.Disconnect()
}

// customElementTagSeq makes each test registration use a tag no earlier run in
// the process has defined. The registry is process-global, so repeated runs
// (go test -count=2) would otherwise hit "already defined".
var customElementTagSeq atomic.Int64

// uniqueCustomElementTag returns base with a per-process sequence suffix.
func uniqueCustomElementTag(base string) string {
	return base + "-" + strconv.FormatInt(customElementTagSeq.Add(1), 10)
}
