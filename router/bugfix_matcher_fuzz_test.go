//go:build !js || !wasm

package router

import "testing"

func FuzzNormalizePathIdempotent(f *testing.F) {
	f.Add("")
	f.Add("/")
	f.Add("/index.html")
	f.Add("/index.html/index.html")
	f.Add("/sub/index.html/index.html")
	f.Add("/sub/INDEX.HTML/Index.Html")
	f.Add("/a/./b/../index.html/index.html")
	f.Add("/index.html/foo")
	f.Add("//sub//index.html//index.html/")
	f.Add("sub/index.html/index.html")
	f.Add("/../index.html")

	f.Fuzz(func(t *testing.T, p string) {
		once := normalizePath(p)
		twice := normalizePath(once)
		if twice != once {
			t.Fatalf("got normalizePath(normalizePath(%q)) = normalizePath(%q) = %q, want %q", p, once, twice, once)
		}
	})
}
