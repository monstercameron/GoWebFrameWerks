package sanitize_test

import (
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func ExampleURL() {
	safe1, ok1 := sanitize.URL("https://example.com/docs")
	safe2, ok2 := sanitize.URL("javascript:alert(1)")

	fmt.Println(safe1, ok1)
	fmt.Println(safe2, ok2)
	// Output:
	// https://example.com/docs true
	// about:blank false
}

func ExampleSrcset() {
	cleaned := sanitize.Srcset("https://cdn.example.com/a.png 1x, javascript:evil() 2x, /img/b.png 2x")
	fmt.Println(cleaned)
	// Output:
	// https://cdn.example.com/a.png 1x, /img/b.png 2x
}

func ExampleIsBlockedAttr() {
	fmt.Println(sanitize.IsBlockedAttr("onclick"))
	fmt.Println(sanitize.IsBlockedAttr("srcdoc"))
	fmt.Println(sanitize.IsBlockedAttr("data-testid"))
	// Output:
	// true
	// true
	// false
}

func ExampleHTML() {
	dirty := `<p onclick="evil()">Hello <a href="javascript:alert(1)">bad</a> and <a href="https://example.com">good</a></p><script>alert(1)</script>`
	safe := sanitize.HTML(dirty, sanitize.DefaultPolicy())
	fmt.Println(safe.String())
	// Output:
	// <p>Hello <a href="about:blank">bad</a> and <a href="https://example.com">good</a></p>
}
