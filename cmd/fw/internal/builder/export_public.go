package builder

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// exportEntryCacheControl keeps the entry document revalidating so a new
	// deploy is picked up at once; the hashed assets it names are immutable.
	exportEntryCacheControl = "no-cache"
	// exportPublicCacheControl is the policy for application public files. They
	// keep their names across deploys, so they must revalidate.
	exportPublicCacheControl = "public, max-age=3600, must-revalidate"
)

// exportHostConfigNames are the generated files that configure a static host.
// A file of the same name in the application's public folder is the
// application's own host configuration: it wins, and the generated one is
// skipped with a warning. Any other generated file that collides with a public
// file fails the export with FW-EXPORT-COLLISION.
var exportHostConfigNames = map[string]bool{
	"nginx.conf":  true,
	"Caddyfile":   true,
	"_headers":    true,
	"vercel.json": true,
}

// publicCacheRule names one public path pattern that gets the revalidating
// cache policy: a root file, or a whole top-level directory.
type publicCacheRule struct {
	name string
	dir  bool
}

// publicCacheRules groups the exported public files by their first path
// segment, so a deep fonts tree costs one rule. Names the host config formats
// cannot express safely are returned in skipped and get no rule.
func publicCacheRules(files []string) (rules []publicCacheRule, skipped []string) {
	seen := make(map[publicCacheRule]bool, len(files))
	for _, f := range files {
		first, _, nested := strings.Cut(f, "/")
		r := publicCacheRule{name: first, dir: nested}
		if !safeRuleName(first) {
			if !seen[r] {
				seen[r] = true
				skipped = append(skipped, first)
			}
			continue
		}
		if !seen[r] {
			seen[r] = true
			rules = append(rules, r)
		}
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].name != rules[j].name {
			return rules[i].name < rules[j].name
		}
		return !rules[i].dir && rules[j].dir
	})
	sort.Strings(skipped)
	return rules, skipped
}

// safeRuleName reports whether name needs no escaping in any host config
// format (nginx locations, Caddy matchers, _headers, vercel.json sources).
func safeRuleName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// rulePath is the URL path pattern prefix for a rule: "/name" or "/dir".
func (r publicCacheRule) rulePath() string { return "/" + r.name }

func nginxCacheLocations(rules []publicCacheRule, iso string) string {
	var b strings.Builder
	loc := func(match, cc string) {
		fmt.Fprintf(&b, "location %s {\n  add_header Cache-Control \"%s\";\n%s}\n", match, cc, iso)
	}
	loc("= /", exportEntryCacheControl)
	loc("= /index.html", exportEntryCacheControl)
	for _, r := range rules {
		if r.dir {
			loc("^~ "+r.rulePath()+"/", exportPublicCacheControl)
		} else {
			loc("= "+r.rulePath(), exportPublicCacheControl)
		}
	}
	return b.String()
}

func caddyCacheLines(rules []publicCacheRule) string {
	var b strings.Builder
	b.WriteString("  @entry path / /index.html\n  header @entry Cache-Control \"" + exportEntryCacheControl + "\"\n")
	if len(rules) > 0 {
		b.WriteString("  @public path")
		for _, r := range rules {
			b.WriteString(" " + r.rulePath())
			if r.dir {
				b.WriteString("/*")
			}
		}
		b.WriteString("\n  header @public Cache-Control \"" + exportPublicCacheControl + "\"\n")
	}
	return b.String()
}

func headersCacheBlocks(rules []publicCacheRule) string {
	var b strings.Builder
	for _, p := range []string{"/", "/index.html"} {
		fmt.Fprintf(&b, "\n%s\n  Cache-Control: %s\n", p, exportEntryCacheControl)
	}
	for _, r := range rules {
		p := r.rulePath()
		if r.dir {
			p += "/*"
		}
		fmt.Fprintf(&b, "\n%s\n  Cache-Control: %s\n", p, exportPublicCacheControl)
	}
	return b.String()
}

// vercelCacheEntries returns headers entries, each preceded by a comma so they
// follow the existing asset entry.
func vercelCacheEntries(rules []publicCacheRule) string {
	var b strings.Builder
	entry := func(source, cc string) {
		fmt.Fprintf(&b, ",\n    {\n      \"source\": %q,\n      \"headers\": [\n        { \"key\": \"Cache-Control\", \"value\": %q }\n      ]\n    }", source, cc)
	}
	entry("/", exportEntryCacheControl)
	entry("/index.html", exportEntryCacheControl)
	for _, r := range rules {
		if r.dir {
			entry(r.rulePath()+"/(.*)", exportPublicCacheControl)
		} else {
			entry(r.rulePath(), exportPublicCacheControl)
		}
	}
	return b.String()
}

// resolveGeneratedCollisions applies the public-versus-generated rule. A
// generated host config file that the public folder also provides is dropped
// (the application's file wins) with a warning; any other generated file that
// shares a path with a public file is an FW-EXPORT-COLLISION error naming both.
func resolveGeneratedCollisions(opts ExportOptions, publicFiles []string, generated map[string][]byte) ([]string, error) {
	public := make(map[string]bool, len(publicFiles))
	for _, f := range publicFiles {
		public[f] = true
	}
	names := make([]string, 0, len(generated))
	for name := range generated {
		names = append(names, name)
	}
	sort.Strings(names)
	var warnings []string
	for _, name := range names {
		if !public[name] {
			continue
		}
		if exportHostConfigNames[name] {
			delete(generated, name)
			warnings = append(warnings, fmt.Sprintf(
				"public %s is used as is: fw skipped the %s it generates for target %s (cache headers, isolation headers and asset rules); add those rules to your file if you need them",
				name, name, opts.Target))
			continue
		}
		return nil, fmt.Errorf("FW-EXPORT-COLLISION: public file '%s' would be overwritten by the generated file '%s'; rename or remove the public file",
			filepath.Join(opts.PublicDir, filepath.FromSlash(name)), filepath.Join(opts.OutDir, filepath.FromSlash(name)))
	}
	return warnings, nil
}

// exportTargetHasCacheRules reports whether the target's generated host config
// carries cache rules.
func exportTargetHasCacheRules(target string) bool {
	switch target {
	case "nginx", "caddy", "cloudflare", "netlify", "vercel":
		return true
	}
	return false
}
