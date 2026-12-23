//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func issue240Page(context.Context) h.Node {
	return h.Main(
		h.A(h.ID("a1"), h.Href("/files/backup-1.zip"), css.UnsafeExternalClass("link big"), h.Lang("en-GB"), h.T("one")),
		h.A(h.ID("a2"), h.Href("/files/backup-2.tar"), css.UnsafeExternalClass("link"), h.Lang("en"), h.T("two")),
		h.A(h.ID("b1"), h.Href("/about"), h.Lang("eng"), h.Data("note", "x]y, z"), h.T("three")),
		h.Input(h.ID("i1"), h.Disabled(true), h.Name("user[mail]")),
	)
}

// Issue #240: the operators of CSS attribute selectors work.
func TestIssue240AttributeOperators(t *testing.T) {
	dom := testkit.Mount(t, issue240Page)
	cases := []struct {
		selector string
		want     int
	}{
		{`a[href*="backup"]`, 2},
		{`a[href*=backup]`, 2},
		{`a[href*="BACKUP"]`, 0},
		{`a[href*="BACKUP" i]`, 2},
		{`a[href*="BACKUP" s]`, 0},
		{`[id^="a"]`, 2},
		{`[id$='1']`, 3},
		{`[href$=".zip"][id^="a"]`, 1},
		{`[class~="big"]`, 1},
		{`[class~="bi"]`, 0},
		{`[class="link big"]`, 1},
		{`[lang|="en"]`, 2},
		{`[id*=""]`, 0},
		{`[data-note="x]y, z"]`, 1},
		{`[data-note="x]y, z"], [id="a1"]`, 2},
		{`[ href = "/about" ]`, 1},
		{`[disabled]`, 1},
		{`[disabled=""]`, 1},
		{`[name="user[mail]"]`, 1},
		{`main > a[href^="/files"]`, 2},
	}
	for _, tc := range cases {
		t.Run(tc.selector, func(t *testing.T) {
			if got := len(dom.QueryAll(tc.selector)); got != tc.want {
				t.Errorf("QueryAll(%s) got %d, want %d", tc.selector, got, tc.want)
			}
		})
	}
}

// Issue #240: a selector that testkit cannot evaluate fails the test, because a
// check that nothing is there would pass without having looked.
func TestIssue240UnsupportedSelectorFails(t *testing.T) {
	cases := []struct{ selector string }{
		{"a:first-child"}, {"a + a"}, {"a ~ a"}, {`[href!="x"]`}, {`[href="x`}, {`[href="x" q]`}, {"a >"}, {"a,"},
	}
	queries := []struct {
		name string
		run  func(*testkit.TestDOM, string)
	}{
		{"QueryAll", func(d *testkit.TestDOM, s string) { d.QueryAll(s) }},
		{"QueryAllHandles", func(d *testkit.TestDOM, s string) { d.QueryAllHandles(s) }},
	}
	for _, q := range queries {
		for _, tc := range cases {
			t.Run(q.name+" "+tc.selector, func(t *testing.T) {
				rec := &recordingTB{TB: t}
				q.run(testkit.Mount(rec, issue240Page), tc.selector)
				if len(rec.errs) != 1 || !strings.Contains(rec.errs[0], "supported are") {
					t.Fatalf("errors for %q got %q, want one that names what is supported", tc.selector, rec.errs)
				}
			})
		}
	}
	rec := &recordingTB{TB: t}
	dom := testkit.Mount(rec, issue240Page)
	if got := len(dom.QueryAll("link")); got != 3 || len(rec.errs) != 0 {
		t.Errorf("QueryAll by role got %d and errors %q, want 3 and none", got, rec.errs)
	}
}
