package tools

import "testing"

// FuzzConvertMarkup checks that the HTML/JSX importer never panics on
// arbitrary, including truncated, markup. Seeds cover tags cut off mid-name,
// mid-attribute and mid-expression.
func FuzzConvertMarkup(f *testing.F) {
	for _, seed := range []string{
		"",
		"<",
		"<div class=\"a\" id='b'><p>{count}</p><input disabled/></div>",
		"<div class=",
		"<!-- open comment",
		"</",
		"<a href={x",
		"x <",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("ConvertMarkup(%q) panicked: %v", src, r)
			}
		}()
		_, _ = ConvertMarkup("fuzz.html", src)
	})
}
