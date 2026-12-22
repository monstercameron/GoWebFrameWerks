//go:build !production

package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const iframeGoodOrigin = "https://www.youtube-nocookie.com"

func iframeOpts(src string) h.IFrameOpts {
	return h.IFrameOpts{
		Src:     src,
		Origins: []string{iframeGoodOrigin},
		Title:   "Me at the zoo",
	}
}

// iframePanicCode runs build and returns the FW-* code of the dev-build panic,
// or "" when it did not panic.
func iframePanicCode(t *testing.T, build func() h.Node) (code errcode.Code) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("panic value %T, want an error carrying an FW-* code", r)
		}
		c, ok := errcode.CodeOf(err)
		if !ok {
			t.Fatalf("panic %v carries no FW-* code", err)
		}
		code = c
	}()
	build()
	return ""
}

func TestIFrameRendersTypedFrame(t *testing.T) {
	ref := new(h.ElRef)
	opts := h.IFrameOpts{
		Src:            iframeGoodOrigin + "/embed/abc?rel=0",
		Origins:        []string{iframeGoodOrigin},
		Title:          "  Me at the zoo  ",
		Allow:          []string{"autoplay", "encrypted-media", "picture-in-picture", "fullscreen"},
		Sandbox:        []string{"allow-scripts", "allow-same-origin", "allow-presentation"},
		ReferrerPolicy: "strict-origin-when-cross-origin",
		Loading:        "lazy",
	}
	node := h.IFrame(opts, h.ID("player"), h.TestID("player"), h.Ref(ref), h.On("load", func(h.Event) {}))
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("IFrame got %T, want *view.ElementNode", node)
	}
	if el.Tag != "iframe" {
		t.Fatalf("tag = %q, want iframe", el.Tag)
	}
	attrs := elemAttrs(el)
	want := map[string]string{
		"src":            iframeGoodOrigin + "/embed/abc?rel=0",
		"title":          "Me at the zoo",
		"allow":          "autoplay; encrypted-media; picture-in-picture; fullscreen",
		"sandbox":        "allow-scripts allow-same-origin allow-presentation",
		"referrerpolicy": "strict-origin-when-cross-origin",
		"loading":        "lazy",
		"id":             "player",
	}
	for name, v := range want {
		if attrs[name] != v {
			t.Fatalf("%s = %q, want %q", name, attrs[name], v)
		}
	}
	var sawRef, sawHandler bool
	for _, it := range el.Items {
		switch it.(type) {
		case view.RefBinding:
			sawRef = true
		case view.EventHandler:
			sawHandler = true
		}
	}
	if !sawRef || !sawHandler {
		t.Fatalf("ref bound %v, load handler bound %v; want both", sawRef, sawHandler)
	}
}

func TestIFrameDefaults(t *testing.T) {
	el := h.IFrame(iframeOpts(iframeGoodOrigin + "/embed/x")).(*view.ElementNode)
	attrs := elemAttrs(el)
	if v, ok := attrs["sandbox"]; !ok || v != "" {
		t.Fatalf("nil Sandbox must emit the most restrictive sandbox=\"\", got %q present=%v", v, ok)
	}
	if _, ok := attrs["allow"]; ok {
		t.Fatalf("nil Allow must omit the allow attribute, got %q", attrs["allow"])
	}
	if attrs["referrerpolicy"] != "strict-origin-when-cross-origin" {
		t.Fatalf("referrerpolicy = %q, want strict-origin-when-cross-origin", attrs["referrerpolicy"])
	}
	if attrs["loading"] != "lazy" {
		t.Fatalf("loading = %q, want lazy", attrs["loading"])
	}
}

func TestIFrameDedupesTokens(t *testing.T) {
	opts := iframeOpts(iframeGoodOrigin + "/embed/x")
	opts.Sandbox = []string{"allow-scripts", "allow-scripts"}
	opts.Allow = []string{"fullscreen", "fullscreen"}
	attrs := elemAttrs(h.IFrame(opts).(*view.ElementNode))
	if attrs["sandbox"] != "allow-scripts" || attrs["allow"] != "fullscreen" {
		t.Fatalf("sandbox=%q allow=%q, want each token once", attrs["sandbox"], attrs["allow"])
	}
}

func TestIFrameSrcOriginMatching(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		origins []string
		allowed bool
	}{
		{name: "exact origin with path", src: "https://www.youtube-nocookie.com/embed/x", origins: []string{iframeGoodOrigin}, allowed: true},
		{name: "root path allowed on the origin", src: "https://www.youtube-nocookie.com/", origins: []string{iframeGoodOrigin + "/"}, allowed: true},
		{name: "explicit default port matches", src: "https://good.com:443/x", origins: []string{"https://good.com"}, allowed: true},
		{name: "percent-encoded query value", src: "https://www.youtube-nocookie.com/embed/a?origin=https%3A%2F%2Fexample.com", origins: []string{iframeGoodOrigin}, allowed: true},
		{name: "percent-encoded Google Maps pb parameter", src: "https://www.google.com/maps/embed?pb=!1m18!1m12!3d37.4!4d-122.1%21", origins: []string{"https://www.google.com"}, allowed: true},
		{name: "percent-encoded fragment", src: "https://good.com/x#a%20b", origins: []string{"https://good.com"}, allowed: true},
		{name: "scheme and host are case-insensitive", src: "HTTPS://GOOD.COM/x", origins: []string{"https://good.com"}, allowed: true},
		{name: "http origin with explicit port", src: "http://good.com:8080/x", origins: []string{"http://good.com:8080"}, allowed: true},
		{name: "several origins, second matches", src: "https://b.example/x", origins: []string{"https://a.example", "https://b.example"}, allowed: true},

		{name: "suffix host is not the origin", src: "https://good.com.evil.com/x", origins: []string{"https://good.com"}},
		{name: "userinfo cannot spoof the host", src: "https://good.com@evil.com/x", origins: []string{"https://good.com"}},
		{name: "userinfo with origin host before it", src: "https://good.com:443@evil.com/x", origins: []string{"https://good.com"}},
		{name: "prefix host is not the origin", src: "https://good.co/x", origins: []string{"https://good.com"}},
		{name: "other scheme on the same host", src: "http://good.com/x", origins: []string{"https://good.com"}},
		{name: "other port on the same host", src: "https://good.com:8443/x", origins: []string{"https://good.com"}},
		{name: "trailing dot is a different host", src: "https://good.com./x", origins: []string{"https://good.com"}},
		{name: "empty origin list allows nothing", src: "https://good.com/x", origins: nil},
		{name: "unrelated origin", src: "https://evil.com/x", origins: []string{"https://good.com"}},

		{name: "relative path", src: "/embed/x", origins: []string{"https://good.com"}},
		{name: "dot-relative path", src: "./embed/x", origins: []string{"https://good.com"}},
		{name: "protocol-relative", src: "//good.com/x", origins: []string{"https://good.com"}},
		{name: "scheme-less host", src: "good.com/x", origins: []string{"https://good.com"}},
		{name: "backslash after scheme", src: "https:\\\\good.com\\x", origins: []string{"https://good.com"}},
		{name: "backslash before userinfo", src: "https://good.com\\@evil.com/x", origins: []string{"https://good.com"}},
		{name: "backslash in path", src: "https://good.com/\\..\\evil", origins: []string{"https://good.com"}},
		{name: "percent-encoded host", src: "https://good%2ecom/x", origins: []string{"https://good.com"}},
		{name: "percent-encoded userinfo", src: "https://good.com%40evil.com/x", origins: []string{"https://good.com"}},
		{name: "percent-encoded dot in the host", src: "https://good%2ecom/", origins: []string{"https://good.com"}},
		{name: "percent-encoded slash before userinfo", src: "https://good.com%2f@evil.com/", origins: []string{"https://good.com"}},
		{name: "percent-encoded port", src: "https://good.com:%34%34%33/x", origins: []string{"https://good.com"}},
		{name: "tab inside the URL", src: "https://good.com\t.evil.com/x", origins: []string{"https://good.com"}},
		{name: "newline inside the URL", src: "https://good.com/x\nhttps://evil.com", origins: []string{"https://good.com"}},
		{name: "leading space", src: " https://good.com/x", origins: []string{"https://good.com"}},
		{name: "trailing space", src: "https://good.com/x ", origins: []string{"https://good.com"}},
		{name: "non-ASCII host", src: "https://gööd.com/x", origins: []string{"https://good.com"}},
		{name: "empty port", src: "https://good.com:/x", origins: []string{"https://good.com"}},
		{name: "port zero", src: "https://good.com:0/x", origins: []string{"https://good.com"}},
		{name: "port out of range", src: "https://good.com:65536/x", origins: []string{"https://good.com"}},
		{name: "non-numeric port", src: "https://good.com:4a3/x", origins: []string{"https://good.com"}},
		{name: "IPv6 literal", src: "https://[::1]/x", origins: []string{"https://good.com"}},
		{name: "empty host", src: "https:///x", origins: []string{"https://good.com"}},
		{name: "empty label", src: "https://good..com/x", origins: []string{"https://good.com"}},
		{name: "leading dot", src: "https://.good.com/x", origins: []string{"https://good.com"}},

		{name: "data URL", src: "data:text/html,<script>alert(1)</script>", origins: []string{"https://good.com"}},
		{name: "javascript URL", src: "javascript:alert(1)", origins: []string{"https://good.com"}},
		{name: "javascript URL with origin-like prefix", src: "javascript://good.com/%0aalert(1)", origins: []string{"https://good.com"}},
		{name: "about URL", src: "about:blank", origins: []string{"https://good.com"}},
		{name: "blob URL", src: "blob:https://good.com/abc", origins: []string{"https://good.com"}},
		{name: "vbscript URL", src: "vbscript://good.com/x", origins: []string{"https://good.com"}},
		{name: "file URL", src: "file://good.com/x", origins: []string{"https://good.com"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := h.IFrameOpts{Src: tc.src, Origins: tc.origins, Title: "t"}
			if tc.allowed {
				el, ok := h.IFrame(opts).(*view.ElementNode)
				if !ok || el.Tag != "iframe" {
					t.Fatalf("IFrame(%q) did not render an iframe", tc.src)
				}
				return
			}
			if code := iframePanicCode(t, func() h.Node { return h.IFrame(opts) }); code != errcode.SecUnsafeURL {
				t.Fatalf("IFrame(%q) panic code = %q, want %q", tc.src, code, errcode.SecUnsafeURL)
			}
		})
	}
}

func TestIFrameRejectsBadOriginList(t *testing.T) {
	tests := []struct {
		name    string
		origins []string
	}{
		{name: "origin with a path", origins: []string{"https://good.com/embed"}},
		{name: "origin with a query", origins: []string{"https://good.com?x=1"}},
		{name: "origin with userinfo", origins: []string{"https://me@good.com"}},
		{name: "origin with a scheme that is not http", origins: []string{"ftp://good.com"}},
		{name: "origin with a typo in the port", origins: []string{"https://good.com:4x3"}},
		{name: "origin that is only a host", origins: []string{"good.com"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := h.IFrameOpts{Src: "https://good.com/x", Origins: tc.origins, Title: "t"}
			if code := iframePanicCode(t, func() h.Node { return h.IFrame(opts) }); code != errcode.IFrameInvalid {
				t.Fatalf("panic code = %q, want %q", code, errcode.IFrameInvalid)
			}
		})
	}
}

func TestIFrameMissingTitlePanics(t *testing.T) {
	for _, title := range []string{"", "   ", "\t\n"} {
		opts := iframeOpts(iframeGoodOrigin + "/embed/x")
		opts.Title = title
		if code := iframePanicCode(t, func() h.Node { return h.IFrame(opts) }); code != errcode.IFrameInvalid {
			t.Fatalf("Title %q: panic code = %q, want %q", title, code, errcode.IFrameInvalid)
		}
	}
}

func TestIFrameRejectsUnknownOptionValues(t *testing.T) {
	tests := []struct {
		name string
		edit func(*h.IFrameOpts)
	}{
		{name: "unknown sandbox token", edit: func(o *h.IFrameOpts) { o.Sandbox = []string{"allow-everything"} }},
		{name: "sandbox tokens joined in one string", edit: func(o *h.IFrameOpts) { o.Sandbox = []string{"allow-scripts allow-forms"} }},
		{name: "empty sandbox token", edit: func(o *h.IFrameOpts) { o.Sandbox = []string{""} }},
		{name: "padded sandbox token", edit: func(o *h.IFrameOpts) { o.Sandbox = []string{" allow-scripts"} }},
		{name: "unknown allow feature", edit: func(o *h.IFrameOpts) { o.Allow = []string{"autoplay; camera 'self' https://evil.com"} }},
		{name: "unknown allow feature alone", edit: func(o *h.IFrameOpts) { o.Allow = []string{"teleport"} }},
		{name: "unknown referrer policy", edit: func(o *h.IFrameOpts) { o.ReferrerPolicy = "always" }},
		{name: "unknown loading", edit: func(o *h.IFrameOpts) { o.Loading = "auto" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := iframeOpts(iframeGoodOrigin + "/embed/x")
			tc.edit(&opts)
			if code := iframePanicCode(t, func() h.Node { return h.IFrame(opts) }); code != errcode.IFrameInvalid {
				t.Fatalf("panic code = %q, want %q", code, errcode.IFrameInvalid)
			}
		})
	}
}

func TestIFrameExtraItemsCannotOverrideFrameAttributes(t *testing.T) {
	tests := []struct {
		name string
		item func() h.Item
		code errcode.Code
	}{
		{name: "generic src", item: func() h.Item { return h.Attr("src", "https://evil.com/x") }, code: errcode.SecUnsafeAttr},
		{name: "generic SRC with case", item: func() h.Item { return h.Attr("SRC", "https://evil.com/x") }, code: errcode.SecUnsafeAttr},
		{name: "bound src", item: func() h.Item {
			return h.BindAttr("src", func(*rx.Track) string { return "https://evil.com/x" })
		}, code: errcode.SecUnsafeAttr},
		{name: "generic sandbox", item: func() h.Item { return h.Attr("sandbox", "") }, code: errcode.IFrameInvalid},
		{name: "generic allow", item: func() h.Item { return h.Attr("allow", "camera") }, code: errcode.IFrameInvalid},
		{name: "generic title", item: func() h.Item { return h.Attr("title", "other") }, code: errcode.IFrameInvalid},
		{name: "generic loading", item: func() h.Item { return h.Attr("loading", "eager") }, code: errcode.IFrameInvalid},
		{name: "generic referrerpolicy", item: func() h.Item { return h.Attr("referrerpolicy", "unsafe-url") }, code: errcode.IFrameInvalid},
		{name: "generic allowfullscreen", item: func() h.Item { return h.Attr("allowfullscreen", "") }, code: errcode.IFrameInvalid},
		{name: "grouped src", item: func() h.Item {
			return h.Group(h.ID("ok"), h.Attr("src", "https://evil.com/x"))
		}, code: errcode.SecUnsafeAttr},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := iframeOpts(iframeGoodOrigin + "/embed/x")
			if code := iframePanicCode(t, func() h.Node { return h.IFrame(opts, tc.item()) }); code != tc.code {
				t.Fatalf("panic code = %q, want %q", code, tc.code)
			}
		})
	}
}

func TestIFrameAllowsNonFrameAttributesAndHandlers(t *testing.T) {
	opts := iframeOpts(iframeGoodOrigin + "/embed/x")
	el := h.IFrame(opts, h.Attr("data-kind", "video"), h.Role("region")).(*view.ElementNode)
	attrs := elemAttrs(el)
	if attrs["data-kind"] != "video" || attrs["role"] != "region" {
		t.Fatalf("extra attributes lost: %v", attrs)
	}
	if attrs["src"] != iframeGoodOrigin+"/embed/x" {
		t.Fatalf("src changed: %q", attrs["src"])
	}
}

func TestIFrameHelperAttributeItemsStillPanicInDev(t *testing.T) {
	// h.Attr already refuses srcdoc before IFrame sees it, so the frame never
	// gets a srcdoc item from the generic path.
	if code := iframePanicCode(t, func() h.Node { return h.IFrame(iframeOpts(iframeGoodOrigin+"/x"), h.Attr("srcdoc", "<b>x</b>")) }); code != errcode.SecUnsafeAttr {
		t.Fatalf("srcdoc through h.Attr: panic code = %q, want %q", code, errcode.SecUnsafeAttr)
	}
}

func TestIFrameServerRenderNeverCarriesConflictingSrc(t *testing.T) {
	// The conflicting src panics in dev before any markup is produced, so no
	// evil URL can reach the SSR output.
	opts := iframeOpts(iframeGoodOrigin + "/embed/x")
	if code := iframePanicCode(t, func() h.Node { return h.IFrame(opts, h.Attr("src", "https://evil.com/x")) }); code != errcode.SecUnsafeAttr {
		t.Fatalf("panic code = %q, want %q", code, errcode.SecUnsafeAttr)
	}
}
