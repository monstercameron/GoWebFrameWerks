package tools

import (
	"strings"
	"testing"
)

func TestVetBranchContextShadowedCallback(t *testing.T) {
	const page = `package page

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var langKey = rx.NewKey[string]()

func Page(ctx context.Context, open rx.Getter[bool]) h.Node {
	ctx = rx.Provide(ctx, langKey, "es")
%s
}
`
	cases := []struct {
		name string
		body string
		want int
	}{
		{
			name: "shadowed callback without WithContext is reported",
			body: `	return h.If(open, func(ctx context.Context) h.Node { return h.T("x") })`,
			want: 1,
		},
		{
			name: "WithContext wrapper clears the report",
			body: `	return h.WithContext(ctx, h.If(open, func(ctx context.Context) h.Node { return h.T("x") }))`,
			want: 0,
		},
		{
			name: "callback with a different parameter name is clean",
			body: `	return h.If(open, func(c context.Context) h.Node { return h.T("x") })`,
			want: 0,
		},
		{
			name: "no rebinding in the function is clean",
			body: `	return h.If(open, func(ctx context.Context) h.Node { return h.T("x") })`,
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := page
			if tc.name == "no rebinding in the function is clean" {
				src = `package page

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func Page(ctx context.Context, open rx.Getter[bool]) h.Node {
	return h.If(open, func(ctx context.Context) h.Node { return h.T("x") })
}
`
			} else {
				src = replaceBody(page, tc.body)
			}
			writeTempGoFile(t, dir, "page/page.go", src)
			res, err := RunVet(dir)
			if err != nil {
				t.Fatal(err)
			}
			got := 0
			for _, d := range res.Diagnostics {
				if d.Code == "FW-VET-BRANCH-CTX" {
					got++
				}
			}
			if got != tc.want {
				t.Fatalf("got %d FW-VET-BRANCH-CTX diagnostics, want %d", got, tc.want)
			}
		})
	}
}

func replaceBody(tmpl, body string) string {
	return strings.Replace(tmpl, "%s", body, 1)
}
