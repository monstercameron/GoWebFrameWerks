package tools

import (
	"strings"
	"testing"
)

// TestUpdateV16ErrorArgIsMethodValue guards issue #32 item 1: validate's
// Error(t) is a tracked read, so h.TextOf(f.Error()) must become
// h.Text(f.Error) and never h.Text(f.Error().Get), which does not compile.
func TestUpdateV16ErrorArgIsMethodValue(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
		gone []string
	}{
		{
			name: "validate field error becomes the getter",
			body: `func view(f *validate.Field[string]) h.Node { return h.TextOf(f.Error()) }`,
			want: []string{"h.Text(f.Error)"},
			gone: []string{"f.Error().Get", "TextOf"},
		},
		{
			name: "handle call still gains Get",
			body: `func view(s *rx.Signal[string]) h.Node { return h.TextOf(form.FieldError("name")) }`,
			want: []string{`h.Text(form.FieldError("name").Get)`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := `package main

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

var _ = rx.New
var _ = validate.Field[string]{}
var form any

` + tc.body + "\n"
			_, got, _ := updateV16Run(t, src, false)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("rewrite missing %q; got:\n%s", w, got)
				}
			}
			for _, g := range tc.gone {
				if strings.Contains(got, g) {
					t.Errorf("rewrite still contains %q; got:\n%s", g, got)
				}
			}
		})
	}
}
