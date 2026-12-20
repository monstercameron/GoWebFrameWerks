//go:build !js || !wasm

package restaurant

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// keyLiteral matches any string literal shaped like a message key of this app.
var keyLiteral = regexp.MustCompile(`"((?:app|nav|role|theme|lang|action|toast|announce|denied|notfound|clock|status|section|floor|wait|res|seat|v|menu|cat|diet|allergen|mod|order|course|line|reason|discount|kds|urgency|bill|split|tip|tender|pay|term|rep|hist|set|sim|perf|err|sync|offline|skip|shortcuts)\.[a-z0-9_]+)"`)

func TestEveryReferencedMessageExists(t *testing.T) {
	have := map[string]bool{}
	for _, table := range allMsgs {
		for k := range table {
			have[k] = true
		}
	}
	for k := range pluralMsgs {
		have[k] = true
	}
	for k := range pluralInteract {
		have[k] = true
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(f, "msgs") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range keyLiteral.FindAllStringSubmatch(string(src), -1) {
			if strings.HasSuffix(m[1], "_") || strings.HasSuffix(m[1], ".") {
				continue // a prefix completed at run time
			}
			if !have[m[1]] {
				t.Errorf("%s uses message key %q that no catalog defines", f, m[1])
			}
		}
	}
}

func TestCatalogsAreComplete(t *testing.T) {
	for _, table := range allMsgs {
		for k, v := range table {
			for i, s := range v {
				if strings.TrimSpace(s) == "" {
					t.Errorf("message %q has an empty %s translation", k, Locales[i])
				}
			}
		}
	}
}
