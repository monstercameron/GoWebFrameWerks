package sanitize_test

import (
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func ExampleIsURLAttr() {
	fmt.Println(sanitize.IsURLAttr("href"))
	fmt.Println(sanitize.IsURLAttr("src"))
	fmt.Println(sanitize.IsURLAttr("xlink:href"))
	fmt.Println(sanitize.IsURLAttr("title"))
	// Output:
	// true
	// true
	// true
	// false
}

func ExampleDefaultPolicy() {
	policy := sanitize.DefaultPolicy()
	fmt.Println(policy.AllowedTags["p"], policy.AllowedTags["script"])
	fmt.Println(policy.AllowedAttrs["href"], policy.AllowedAttrs["onclick"])
	// Output:
	// true false
	// true false
}

func ExamplePolicy() {
	strict := sanitize.Policy{
		AllowedTags:  map[string]bool{"b": true, "em": true},
		AllowedAttrs: map[string]bool{},
	}

	safe := sanitize.HTML(`<p><b>Hello</b> <a href="https://example.com">link</a> <em>world</em></p>`, strict)
	fmt.Println(safe.String())
	// Output:
	// <b>Hello</b> link <em>world</em>
}

func ExampleTrustedHTML() {
	audited := sanitize.TrustedHTML(`<span class="badge">Ready</span>`)
	fmt.Println(audited.String())
	// Output:
	// <span class="badge">Ready</span>
}

func ExampleSafeHTML_String() {
	safe := sanitize.HTML(`<strong>Note</strong><img src="x" onerror="alert(1)">`, sanitize.DefaultPolicy())
	fmt.Println(safe.String())
	// Output:
	// <strong>Note</strong><img src="x">
}

func ExampleURL_whitespaceAndRelative() {
	for _, raw := range []string{
		"java\tscript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"/docs/getting-started",
		"mailto:team@example.com",
	} {
		safe, ok := sanitize.URL(raw)
		fmt.Printf("%v -> %s\n", ok, safe)
	}
	// Output:
	// false -> about:blank
	// false -> about:blank
	// true -> /docs/getting-started
	// true -> mailto:team@example.com
}
