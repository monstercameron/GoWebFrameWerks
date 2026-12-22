//go:build !js || !wasm

package sanitize

import (
	"slices"
	"testing"
)

// TestProsePolicyAllowlist pins what ProsePolicy adds to DefaultPolicy.
func TestProsePolicyAllowlist(t *testing.T) {
	pol := ProsePolicy()
	def := DefaultPolicy()
	added := []string{"del", "sup", "sub", "kbd", "abbr", "figure", "figcaption", "caption", "dl", "dt", "dd", "details", "summary", "picture", "source"}
	addedAttrs := []string{"id", "class", "loading", "decoding", "start", "reversed", "align", "datetime", "cite", "lang", "sizes", "media", "type", "open"}
	for _, tag := range added {
		if !pol.AllowedTags[tag] {
			t.Errorf("ProsePolicy AllowedTags[%q] = false, want true", tag)
		}
	}
	for _, attr := range addedAttrs {
		if !pol.AllowedAttrs[attr] {
			t.Errorf("ProsePolicy AllowedAttrs[%q] = false, want true", attr)
		}
	}
	for tag := range def.AllowedTags {
		if !pol.AllowedTags[tag] {
			t.Errorf("ProsePolicy dropped DefaultPolicy tag %q", tag)
		}
	}
	for attr := range def.AllowedAttrs {
		if !pol.AllowedAttrs[attr] {
			t.Errorf("ProsePolicy dropped DefaultPolicy attribute %q", attr)
		}
	}
	if got, want := len(pol.AllowedTags), len(def.AllowedTags)+len(added); got != want {
		t.Errorf("len(ProsePolicy.AllowedTags) = %d, want %d", got, want)
	}
	if got, want := len(pol.AllowedAttrs), len(def.AllowedAttrs)+len(addedAttrs); got != want {
		t.Errorf("len(ProsePolicy.AllowedAttrs) = %d, want %d", got, want)
	}
	for _, bad := range []string{"name", "style", "script", "iframe", "onclick", "srcdoc", "form", "input"} {
		if pol.AllowedTags[bad] || pol.AllowedAttrs[bad] {
			t.Errorf("ProsePolicy allows %q, want it blocked", bad)
		}
	}
}

// TestProsePolicyXSS runs hostile and ordinary prose through ProsePolicy and
// compares the exact output. Each want value was reasoned out from the rules
// in the ProsePolicy godoc, not copied from the sanitizer.
func TestProsePolicyXSS(t *testing.T) {
	pol := ProsePolicy()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		// id: the allowed charset keeps heading anchors and footnote links.
		{name: "heading anchor id", raw: `<h2 id="setup">Setup</h2>`, want: `<h2 id="setup">Setup</h2>`},
		{name: "footnote ids keep their colon", raw: `<sup id="fnref:1"><a href="#fn:1" class="footnote-ref">1</a></sup>`,
			want: `<sup id="fnref:1"><a href="#fn:1" class="footnote-ref">1</a></sup>`},
		{name: "id breaking out of a quoted value", raw: `<h2 id='x" onmouseover="alert(1)'>x</h2>`, want: `<h2>x</h2>`},
		{name: "id quote smuggled as entity", raw: `<h2 id="a&quot; onclick=&quot;x">y</h2>`, want: `<h2>y</h2>`},
		{name: "id with a space", raw: `<h2 id="a b">x</h2>`, want: `<h2>x</h2>`},
		{name: "id with markup as entities", raw: `<h2 id="&lt;script&gt;">x</h2>`, want: `<h2>x</h2>`},
		{name: "id with a dot", raw: `<h2 id="a.b">x</h2>`, want: `<h2>x</h2>`},
		{name: "bare id names nothing", raw: `<h2 id>x</h2>`, want: `<h2>x</h2>`},
		{name: "empty id", raw: `<h2 id="">x</h2>`, want: `<h2>x</h2>`},

		// class: prefix allowlist, token by token.
		{name: "language class for highlighting", raw: `<pre><code class="language-go">x</code></pre>`,
			want: `<pre><code class="language-go">x</code></pre>`},
		{name: "language-c++ keeps plus signs", raw: `<code class="language-c++">x</code>`, want: `<code class="language-c++">x</code>`},
		{name: "class keeps good tokens and drops the rest", raw: `<code class="evil language-c++ onclick=x lang-en">y</code>`,
			want: `<code class="language-c++ lang-en">y</code>`},
		{name: "class with no allowed token is dropped", raw: `<code class="evil other">y</code>`, want: `<code>y</code>`},
		{name: "class token with a semicolon", raw: `<code class="language-go;x">y</code>`, want: `<code>y</code>`},
		{name: "footnote classes", raw: `<a class="footnote-backref" href="#fnref:1">↩</a>`,
			want: `<a class="footnote-backref" href="#fnref:1">↩</a>`},
		{name: "bare class names nothing", raw: `<code class>x</code>`, want: `<code>x</code>`},

		// srcset: each candidate is sanitized on its own.
		{name: "srcset drops unsafe candidates and keeps the rest",
			raw:  `<img src="/a.png" srcset="javascript:alert(1) 1x, /b.png 2x, data:image/png;base64,AAAA 3x">`,
			want: `<img src="/a.png" srcset="/b.png 2x">`},
		{name: "source srcset in picture", raw: `<picture><source srcset="/a.webp 1x, javascript:x 2x" type="image/webp"><img src="/a.jpg" alt="x"></picture>`,
			want: `<picture><source srcset="/a.webp 1x" type="image/webp"><img src="/a.jpg" alt="x"></picture>`},

		// cite is a URL attribute, like href.
		{name: "cite javascript is replaced", raw: `<blockquote cite="javascript:alert(1)">q</blockquote>`,
			want: `<blockquote cite="about:blank">q</blockquote>`},
		{name: "cite https is kept", raw: `<blockquote cite="https://example.com/a">q</blockquote>`,
			want: `<blockquote cite="https://example.com/a">q</blockquote>`},
		{name: "href javascript is replaced", raw: `<a href="javascript:alert(1)">x</a>`, want: `<a href="about:blank">x</a>`},

		// details and summary: open is a plain boolean, handlers are not.
		{name: "details open", raw: `<details open><summary>More</summary><p>Body</p></details>`,
			want: `<details open><summary>More</summary><p>Body</p></details>`},
		{name: "ontoggle on details is dropped", raw: `<details ontoggle="alert(1)"><summary>x</summary></details>`,
			want: `<details><summary>x</summary></details>`},

		// Markdown output that DefaultPolicy used to lose.
		{name: "inline elements", raw: `<p><del>old</del> <sup>1</sup>x<sub>2</sub> <kbd>Ctrl</kbd> <abbr title="HyperText">HTML</abbr></p>`,
			want: `<p><del>old</del> <sup>1</sup>x<sub>2</sub> <kbd>Ctrl</kbd> <abbr title="HyperText">HTML</abbr></p>`},
		{name: "del with datetime", raw: `<del datetime="2026-01-01">x</del>`, want: `<del datetime="2026-01-01">x</del>`},
		{name: "figure with caption", raw: `<figure><img src="/a.png" alt="a"><figcaption>cap</figcaption></figure>`,
			want: `<figure><img src="/a.png" alt="a"><figcaption>cap</figcaption></figure>`},
		{name: "definition list", raw: `<dl><dt>T</dt><dd>D</dd></dl>`, want: `<dl><dt>T</dt><dd>D</dd></dl>`},
		{name: "lazy image", raw: `<img src="/a.png" alt="a" loading="lazy" decoding="async">`,
			want: `<img src="/a.png" alt="a" loading="lazy" decoding="async">`},
		{name: "ordered list start and reversed", raw: `<ol start="3" reversed><li>a</li></ol>`,
			want: `<ol start="3" reversed><li>a</li></ol>`},
		{name: "table cell align", raw: `<table><tr><th align="center">h</th><td align="right">v</td></tr></table>`,
			want: `<table><tr><th align="center">h</th><td align="right">v</td></tr></table>`},
		{name: "lang is kept, dir is not", raw: `<p lang="ar" dir="rtl">x</p>`, want: `<p lang="ar">x</p>`},

		// Still blocked: the additions do not reopen the old holes.
		{name: "script is dropped with its body", raw: `<p>a<script>alert(1)</script>b</p>`, want: `<p>ab</p>`},
		{name: "style attribute is dropped", raw: `<p style="color:red">x</p>`, want: `<p>x</p>`},
		{name: "name attribute is dropped", raw: `<a name="x" href="/">y</a>`, want: `<a href="/">y</a>`},
		{name: "iframe srcdoc is dropped with its element", raw: `<iframe srcdoc="<script>alert(1)</script>"></iframe>`, want: ``},
		{name: "form controls are dropped", raw: `<form action="javascript:alert(1)"><input name="x"></form>`, want: ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, pol).String()
			if got != tc.want {
				t.Fatalf("HTML(%q)\n got: %q\nwant: %q", tc.raw, got, tc.want)
			}
		})
	}
}

// TestDefaultPolicyUnchangedByProsePolicy keeps the DefaultPolicy results that
// ProsePolicy changes. DefaultPolicy must still drop everything new.
func TestDefaultPolicyUnchangedByProsePolicy(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "id dropped", raw: `<h2 id="setup">x</h2>`, want: `<h2>x</h2>`},
		{name: "class dropped", raw: `<code class="language-go">x</code>`, want: `<code>x</code>`},
		{name: "loading dropped", raw: `<img src="/a.png" loading="lazy">`, want: `<img src="/a.png">`},
		{name: "del dropped", raw: `<del>x</del>`, want: `x`},
		{name: "details dropped", raw: `<details open><summary>x</summary></details>`, want: `x`},
		{name: "figure dropped", raw: `<figure>x</figure>`, want: `x`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HTML(tc.raw, DefaultPolicy()).String()
			if got != tc.want {
				t.Fatalf("HTML(%q) under DefaultPolicy = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// TestPolicyIDRuleOnlyForProsePolicy checks that the id charset rule is opt-in:
// a literal policy that allows id passes it through unchanged, as before,
// while ProsePolicy, and copies made from it, enforce the rule.
func TestPolicyIDRuleOnlyForProsePolicy(t *testing.T) {
	literal := Policy{
		AllowedTags:  map[string]bool{"p": true},
		AllowedAttrs: map[string]bool{"id": true, "class": true},
	}
	prose := ProsePolicy()
	cases := []struct {
		name string
		pol  Policy
		raw  string
		want string
	}{
		{name: "literal keeps a dotted id", pol: literal, raw: `<p id="a.b" class="x">y</p>`, want: `<p id="a.b" class="x">y</p>`},
		{name: "literal keeps a spaced id", pol: literal, raw: `<p id="a b">y</p>`, want: `<p id="a b">y</p>`},
		{name: "literal keeps a bare id", pol: literal, raw: `<p id>y</p>`, want: `<p id>y</p>`},
		{name: "prose drops a dotted id", pol: prose, raw: `<p id="a.b">y</p>`, want: `<p>y</p>`},
		{name: "clone of prose keeps the id rule", pol: prose.Clone(), raw: `<p id="a.b">y</p>`, want: `<p>y</p>`},
		{name: "With on prose keeps the id rule", pol: prose.With([]string{"em"}, nil), raw: `<p id="a.b">y</p>`, want: `<p>y</p>`},
		{name: "With on literal does not add the rule", pol: literal.With(nil, []string{"title"}), raw: `<p id="a.b">y</p>`, want: `<p id="a.b">y</p>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTML(tc.raw, tc.pol).String(); got != tc.want {
				t.Fatalf("HTML(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestPolicyCloneIsDeep(t *testing.T) {
	orig := ProsePolicy()
	clone := orig.Clone()

	// Editing the clone must not reach the original.
	clone.AllowedTags["script"] = true
	clone.AllowedTags["p"] = false
	clone.AllowedAttrs["onclick"] = true
	clone.AllowedAttrs["id"] = false
	clone.classPrefixes[0] = "x-"
	clone.classPrefixes = append(clone.classPrefixes, "evil-")

	if orig.AllowedTags["script"] || !orig.AllowedTags["p"] {
		t.Error("editing clone.AllowedTags changed the original")
	}
	if orig.AllowedAttrs["onclick"] || !orig.AllowedAttrs["id"] {
		t.Error("editing clone.AllowedAttrs changed the original")
	}
	if want := []string{"language-", "lang-", "footnote"}; !slices.Equal(orig.classPrefixes, want) {
		t.Errorf("editing clone.classPrefixes changed the original: %v, want %v", orig.classPrefixes, want)
	}

	// Editing the original must not reach the clone either.
	orig.AllowedTags["iframe"] = true
	orig.classPrefixes = nil
	if clone.AllowedTags["iframe"] {
		t.Error("editing the original's AllowedTags changed the clone")
	}
	if clone.classPrefixes == nil {
		t.Error("clearing the original's classPrefixes changed the clone")
	}

	// A fresh ProsePolicy is unaffected by edits made to earlier ones.
	got := HTML(`<h2 id="a">a</h2><code class="evil language-go">b</code>`, ProsePolicy()).String()
	if want := `<h2 id="a">a</h2><code class="language-go">b</code>`; got != want {
		t.Fatalf("fresh ProsePolicy output = %q, want %q", got, want)
	}
}

func TestPolicyCloneKeepsNilAndEmpty(t *testing.T) {
	zero := Policy{}.Clone()
	if zero.AllowedTags != nil || zero.AllowedAttrs != nil || zero.classPrefixes != nil {
		t.Fatalf("Clone of zero Policy = %+v, want all nil", zero)
	}
	if got, want := HTML(`<h2>a</h2><b>b</b>`, zero).String(), HTML(`<h2>a</h2><b>b</b>`, DefaultPolicy()).String(); got != want {
		t.Errorf("clone of zero Policy = %q, want the DefaultPolicy result %q", got, want)
	}

	// An empty but non-nil class prefix list allows no class tokens at all,
	// and Clone must not turn that into an unrestricted class.
	none := ProsePolicy()
	none.classPrefixes = []string{}
	got := HTML(`<code class="language-go">x</code>`, none.Clone()).String()
	if want := `<code>x</code>`; got != want {
		t.Fatalf("empty classPrefixes clone = %q, want %q", got, want)
	}
}

func TestPolicyWith(t *testing.T) {
	base := DefaultPolicy()
	ext := base.With([]string{"Del"}, []string{"ID"})

	if !ext.AllowedTags["del"] || !ext.AllowedAttrs["id"] {
		t.Fatalf("With did not add lowercased names: tags=%v attrs=%v", ext.AllowedTags, ext.AllowedAttrs)
	}
	if base.AllowedTags["del"] || base.AllowedAttrs["id"] {
		t.Fatal("With changed the receiver")
	}
	if got, want := HTML(`<del id="a">x</del>`, ext).String(), `<del id="a">x</del>`; got != want {
		t.Errorf("HTML with extended policy = %q, want %q", got, want)
	}
	if got, want := HTML(`<del id="a">x</del>`, base).String(), `x`; got != want {
		t.Errorf("HTML with receiver = %q, want %q", got, want)
	}
}

func TestPolicyWithKeepsClassRules(t *testing.T) {
	ext := ProsePolicy().With(nil, []string{"class"})
	got := HTML(`<code class="evil language-go">x</code>`, ext).String()
	if want := `<code class="language-go">x</code>`; got != want {
		t.Fatalf("With on ProsePolicy lost the class rule: got %q, want %q", got, want)
	}
}

func TestPolicyWithZeroPolicyAllowsOnlyGivenNames(t *testing.T) {
	pol := Policy{}.With([]string{"p"}, nil)
	if got, want := HTML(`<p>a</p><b>b</b>`, pol).String(), `<p>a</p>b`; got != want {
		t.Fatalf("HTML = %q, want %q", got, want)
	}
}

func TestPolicyWithCannotAllowDangerousNames(t *testing.T) {
	pol := DefaultPolicy().With(
		[]string{"script", "iframe", "svg"},
		[]string{"onclick", "style", "srcdoc", "href"},
	)
	got := HTML(`<script>x</script><p onclick="a" style="b" srcdoc="c">y</p><iframe></iframe>`, pol).String()
	if want := `<p>y</p>`; got != want {
		t.Fatalf("HTML = %q, want %q", got, want)
	}
}
