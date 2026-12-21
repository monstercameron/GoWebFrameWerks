package telemetry

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"no query", "http://h/a/b", "http://h/a/b"},
		{"token param", "http://h/a?token=abc123&page=2", "http://h/a?token=" + Redacted + "&page=2"},
		{"api key param", "http://h/a?api_key=zzz", "http://h/a?api_key=" + Redacted},
		{"bare key", "http://h/a?key=zzz&q=1", "http://h/a?key=" + Redacted + "&q=1"},
		{"oauth code", "http://h/cb?code=xyz&state=ok", "http://h/cb?code=" + Redacted + "&state=ok"},
		{"encoded name", "http://h/a?access%5Ftoken=abc", "http://h/a?access%5Ftoken=" + Redacted},
		{"userinfo", "http://user:pw@h/a", "http://h/a"},
		{"fragment", "http://h/a#secret", "http://h/a"},
		{"value looks like a key", "http://h/a?q=sk_live_ABCDEFGH1234", "http://h/a?q=" + Redacted},
		{"plain param kept", "http://h/rpc/Foo?page=2&sort=asc", "http://h/rpc/Foo?page=2&sort=asc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactURL(tc.in); got != tc.want {
				t.Errorf("RedactURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedactHeader(t *testing.T) {
	tests := []struct {
		name, header, value, want string
	}{
		{"authorization", "Authorization", "Bearer abcdef123456", Redacted},
		{"cookie", "Cookie", "sid=1; theme=dark", Redacted},
		{"set-cookie", "set-cookie", "sid=1; HttpOnly", Redacted},
		{"x-api-key", "X-Api-Key", "k123456", Redacted},
		{"csrf", "X-CSRF-Token", "t", Redacted},
		{"plain", "Content-Type", "application/json", "application/json"},
		{"value with bearer", "X-Debug", "got Bearer abcdef123456 here", "got Bearer " + Redacted + " here"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactHeader(tc.header, tc.value); got != tc.want {
				t.Errorf("RedactHeader(%q, %q) = %q, want %q", tc.header, tc.value, got, tc.want)
			}
		})
	}
}

func TestRedactBody(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		wantHas  []string
		wantNone []string
	}{
		{
			name:     "json secret keys",
			in:       `{"code":"FW-RPC-FORBIDDEN","message":"no","password":"hunter2","nested":{"apiKey":"abc"}}`,
			wantHas:  []string{`"code":"FW-RPC-FORBIDDEN"`, `"message":"no"`},
			wantNone: []string{"hunter2", `"abc"`},
		},
		{
			name:     "json bearer in a string",
			in:       `{"note":"sent Bearer abcdefghijkl"}`,
			wantHas:  []string{Redacted},
			wantNone: []string{"abcdefghijkl"},
		},
		{
			name:     "text pairs",
			in:       "token=abc123 user=ada password: hunter2",
			wantHas:  []string{"user=ada"},
			wantNone: []string{"abc123", "hunter2"},
		},
		{
			name:     "email",
			in:       `{"to":"ada@example.com"}`,
			wantNone: []string{"ada@example.com"},
		},
		{
			name:     "jwt",
			in:       "id eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk0",
			wantNone: []string{"eyJhbGci"},
		},
		{
			name:     "card with spaces",
			in:       "card 4111 1111 1111 1111 ok",
			wantNone: []string{"4111 1111"},
		},
		{
			name:    "timestamp is not a card",
			in:      `{"at":1700000000000}`,
			wantHas: []string{"1700000000000"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactBody(tc.in)
			for _, w := range tc.wantHas {
				if !strings.Contains(got, w) {
					t.Errorf("RedactBody(%q) = %q, want it to contain %q", tc.in, got, w)
				}
			}
			for _, w := range tc.wantNone {
				if strings.Contains(got, w) {
					t.Errorf("RedactBody(%q) = %q, want no %q", tc.in, got, w)
				}
			}
		})
	}
}

func TestRedactBodyTruncates(t *testing.T) {
	got := RedactBody(strings.Repeat("a", MaxBodyBytes*2))
	if len(got) > MaxBodyBytes+8 {
		t.Errorf("len(RedactBody(long)) = %d, want at most %d", len(got), MaxBodyBytes+8)
	}
}

// repoRoot returns the root module directory by walking up to the go.mod that
// names it, or "" when the test runs outside the repository.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.HasPrefix(string(raw), "module github.com/monstercameron/GoWebFrameWerks\n") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// quotedListIn returns the string literals of the Go list declared as name in src.
func quotedListIn(src, name string) []string {
	re := regexp.MustCompile(`(?s)` + name + `\s*=\s*(?:\[\.\.\.\]|\[\])string\{(.*?)\n\}`)
	m := re.FindStringSubmatch(src)
	if m == nil {
		return nil
	}
	var out []string
	for _, lit := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(m[1], -1) {
		out = append(out, lit[1])
	}
	return out
}

// TestRulesCoverFwlogAndReplay fails when the fwlog or replay redaction lists
// gain an entry this package's copy lacks. cmd/fw cannot import those
// packages (it does not depend on the root module), so the lists are copied;
// this test keeps the copy honest.
func TestRulesCoverFwlogAndReplay(t *testing.T) {
	root := repoRoot(t)
	if root == "" {
		t.Skip("root module sources not found")
	}
	read := func(rel string) string {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Skipf("%s not readable: %v", rel, err)
		}
		return string(raw)
	}
	fwlog := read("fwlog/redact.go")
	flight := read("replay/flight_keys.go")
	covered := func(name string) bool { return IsSensitiveName(name) }
	for _, k := range quotedListIn(fwlog, "sensitiveKeySubstrings") {
		if !covered(k) {
			t.Errorf("fwlog sensitive key %q is not covered by IsSensitiveName", k)
		}
	}
	for _, k := range quotedListIn(fwlog, "sensitiveQueryParams") {
		if !covered(k) {
			t.Errorf("fwlog sensitive query parameter %q is not covered by IsSensitiveName", k)
		}
	}
	for _, k := range quotedListIn(flight, "sensitiveKeySubstrings") {
		if !covered(k) {
			t.Errorf("replay sensitive key %q is not covered by IsSensitiveName", k)
		}
	}
	for _, k := range quotedListIn(flight, "sensitiveKeyExactTokens") {
		if !covered(k) {
			t.Errorf("replay sensitive exact key %q is not covered by IsSensitiveName", k)
		}
	}
	var prefixes []string
	prefixes = append(prefixes, quotedListIn(fwlog, "apiKeyPrefixes")...)
	prefixes = append(prefixes, quotedListIn(flight, "tokenPrefixes")...)
	if len(prefixes) == 0 {
		t.Fatal("found no token prefix lists in fwlog or replay; the sources moved")
	}
	for _, p := range prefixes {
		secret := "x " + p + "ABCDEFGHIJ1234"
		if got := RedactText(secret); strings.Contains(got, "ABCDEFGHIJ1234") {
			t.Errorf("RedactText(%q) = %q, want the %q key redacted", secret, got, p)
		}
	}
}
