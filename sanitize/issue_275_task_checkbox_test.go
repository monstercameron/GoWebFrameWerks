//go:build !js || !wasm

package sanitize

import "testing"

func TestIssue275ProsePolicyTaskListCheckboxes(t *testing.T) {
	prose := ProsePolicy()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "checked goldmark checkbox",
			raw:  `<li><input checked="" disabled="" type="checkbox"> Done</li>`,
			want: `<li><input type="checkbox" checked="" disabled=""> Done</li>`,
		},
		{
			name: "unchecked goldmark checkbox",
			raw:  `<li><input disabled="" type="checkbox"> Todo</li>`,
			want: `<li><input type="checkbox" disabled=""> Todo</li>`,
		},
		{
			name: "forces disabled and strips extra attrs",
			raw:  `<input type="CHECKBOX" name="evil" id="x" onclick="alert(1)" value="1" form="f">`,
			want: `<input type="checkbox" disabled="">`,
		},
		{
			name: "checked bare boolean attribute",
			raw:  `<input type="checkbox" checked>`,
			want: `<input type="checkbox" checked="" disabled="">`,
		},
		{
			name: "entity-encoded checkbox type",
			raw:  `<input type="&#99;heckbox" checked>`,
			want: `<input type="checkbox" checked="" disabled="">`,
		},
		{
			name: "duplicate type keeps first (HTML5 rule)",
			raw:  `<input type="password" type="checkbox">`,
			want: ``,
		},
		{
			name: "text input dropped",
			raw:  `<input type="text" name="q">`,
			want: ``,
		},
		{
			name: "hidden input dropped",
			raw:  `<input type="hidden" name="csrf" value="abc">`,
			want: ``,
		},
		{
			name: "bare input dropped",
			raw:  `<input name="x">`,
			want: ``,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, prose).String()
			if got != tc.want {
				t.Fatalf("HTML(%q, ProsePolicy)\n got: %q\nwant: %q", tc.raw, got, tc.want)
			}
			// Idempotent.
			if again := HTML(got, prose).String(); again != got {
				t.Fatalf("not idempotent: %q -> %q", got, again)
			}
		})
	}

	// DefaultPolicy must still strip task-list checkboxes.
	if got := HTML(`<li><input checked="" disabled="" type="checkbox"> Done</li>`, DefaultPolicy()).String(); got != `<li> Done</li>` {
		t.Fatalf("DefaultPolicy allowed checkbox: got %q", got)
	}

	// Clone and With preserve allowTaskCheckbox.
	cloned := prose.Clone()
	if got := HTML(`<input type="checkbox" checked>`, cloned).String(); got != `<input type="checkbox" checked="" disabled="">` {
		t.Fatalf("Clone dropped allowTaskCheckbox: got %q", got)
	}
	extended := prose.With([]string{"mark"}, nil)
	if got := HTML(`<input type="checkbox">`, extended).String(); got != `<input type="checkbox" disabled="">` {
		t.Fatalf("With dropped allowTaskCheckbox: got %q", got)
	}
}
