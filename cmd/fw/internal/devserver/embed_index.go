package devserver

import (
	"path"
	"strconv"
	"strings"
	"unicode"
)

// embedPattern is one pattern of a //go:embed directive.
type embedPattern struct {
	elems []string // the pattern's path elements, from the project root
	depth int      // how many of them name the package directory, literally
	all   bool     // the pattern has the all: prefix
}

// embedIndex holds the //go:embed patterns of the project's Go files. It is
// read from the source text, not from `go list`, because it must also know the
// patterns of a project that does not build: a pattern that matches no file yet
// is a build error, and adding the file is the fix.
type embedIndex map[string][]embedPattern // by slash-separated file path

// set replaces the patterns of the Go file rel with those in src, and reports
// whether the file has any.
func (x embedIndex) set(rel string, src []byte) bool {
	delete(x, rel)
	if strings.HasSuffix(rel, "_test.go") {
		return false // test files are not part of the app
	}
	var dir []string
	if d := path.Dir(rel); d != "." {
		dir = strings.Split(d, "/")
	}
	var pats []embedPattern
	for _, p := range embedPatterns(string(src)) {
		p, all := strings.CutPrefix(p, "all:")
		elems := append(append([]string(nil), dir...), strings.Split(path.Clean(p), "/")...)
		pats = append(pats, embedPattern{elems: elems, depth: len(dir), all: all})
	}
	if len(pats) > 0 {
		x[rel] = pats
	}
	return len(pats) > 0
}

// matches reports whether some pattern embeds the file rel, whether or not the
// file exists. As in the go command, a pattern that names a directory embeds
// its tree except names that begin with "." or "_", unless it has all:.
func (x embedIndex) matches(rel string) bool {
	elems := strings.Split(rel, "/")
	return x.any(func(p embedPattern) bool {
		return len(elems) >= len(p.elems) && p.matchPrefix(elems, len(p.elems)) && p.embedsBelow(elems)
	})
}

// reaches reports whether some pattern can embed a file below the directory rel.
func (x embedIndex) reaches(rel string) bool {
	elems := strings.Split(rel, "/")
	return x.any(func(p embedPattern) bool {
		return p.matchPrefix(elems, min(len(elems), len(p.elems))) && p.embedsBelow(elems)
	})
}

func (x embedIndex) any(fn func(embedPattern) bool) bool {
	for _, pats := range x {
		for _, p := range pats {
			if fn(p) {
				return true
			}
		}
	}
	return false
}

// matchPrefix reports whether the first n elements of elems match the pattern's.
func (p embedPattern) matchPrefix(elems []string, n int) bool {
	for i := range n {
		if i < p.depth {
			if elems[i] != p.elems[i] {
				return false
			}
		} else if ok, err := path.Match(p.elems[i], elems[i]); err != nil || !ok {
			return false
		}
	}
	return true
}

// embedsBelow reports whether the elements past the pattern itself are ones a
// matched directory brings along.
func (p embedPattern) embedsBelow(elems []string) bool {
	if p.all || len(elems) <= len(p.elems) {
		return true
	}
	for _, e := range elems[len(p.elems):] {
		if strings.HasPrefix(e, ".") || strings.HasPrefix(e, "_") {
			return false
		}
	}
	return true
}

// embedPatterns returns the patterns of every //go:embed line in src. It works
// line by line, so it also reads a file with a syntax error.
func embedPatterns(src string) []string {
	const directive = "//go:embed"
	if !strings.Contains(src, directive) {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(src, "\n") {
		args, ok := strings.CutPrefix(strings.TrimSpace(line), directive)
		if !ok || args == "" || (args[0] != ' ' && args[0] != '\t') {
			continue
		}
		for args = strings.TrimSpace(args); args != ""; args = strings.TrimSpace(args) {
			if args[0] == '"' || args[0] == '`' {
				quoted, err := strconv.QuotedPrefix(args)
				if err != nil {
					break // the build reports the malformed directive
				}
				pat, _ := strconv.Unquote(quoted) // QuotedPrefix checked it
				out = append(out, pat)
				args = args[len(quoted):]
				continue
			}
			end := strings.IndexFunc(args, unicode.IsSpace)
			if end < 0 {
				end = len(args)
			}
			out = append(out, args[:end])
			args = args[end:]
		}
	}
	return out
}
