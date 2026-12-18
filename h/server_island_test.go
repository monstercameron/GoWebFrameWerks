package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestServerIslandAttrsAndOptions(t *testing.T) {
	fallback := Span(T("Loading..."))
	node := ServerIsland(
		"/_fw/islands/user-card",
		fallback,
		ServerIslandProps("abc123token"),
		ServerIslandID("user-card-1"),
	)

	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	if el.Tag != "div" {
		t.Fatalf("tag = %q, want %q", el.Tag, "div")
	}

	attrs := make(map[string]string)
	var hasFallback bool
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Set {
			attrs[a.Name] = a.Value
		}
		if it == fallback {
			hasFallback = true
		}
	}

	if got := attrs["data-fw-server-island"]; got != "/_fw/islands/user-card" {
		t.Errorf("data-fw-server-island = %q, want %q", got, "/_fw/islands/user-card")
	}
	if got := attrs["data-fw-props"]; got != "abc123token" {
		t.Errorf("data-fw-props = %q, want %q", got, "abc123token")
	}
	if got := attrs["id"]; got != "user-card-1" {
		t.Errorf("id = %q, want %q", got, "user-card-1")
	}
	if !hasFallback {
		t.Errorf("fallback node missing from server island children")
	}
}

func TestServerIslandOmitsOptionalAttrs(t *testing.T) {
	node := ServerIsland("/_fw/islands/cart", nil)
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && (a.Name == "data-fw-props" || a.Name == "id") {
			t.Fatalf("unexpected optional attr %q = %q", a.Name, a.Value)
		}
	}
}

func TestServerIslandRejectsUnsafeSchemes(t *testing.T) {
	cases := []string{
		"",
		"javascript:alert(1)",
		"java\tscript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
	}
	for _, ep := range cases {
		t.Run(ep, func(t *testing.T) {
			fallback := Span(T("Safe fallback"))
			node := ServerIsland(ep, fallback, ServerIslandProps("tok"))
			if node != fallback {
				t.Fatalf("endpoint %q: expected fallback node to be returned directly, got %T", ep, node)
			}
		})
	}
}

func TestServerIslandAllowsSafeHTTPScheme(t *testing.T) {
	node := ServerIsland("https://api.example.com/islands/banner", Span(T("Banner")))
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	var got string
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == "data-fw-server-island" {
			got = a.Value
		}
	}
	if got != "https://api.example.com/islands/banner" {
		t.Fatalf("data-fw-server-island = %q, want safe https URL", got)
	}
}
