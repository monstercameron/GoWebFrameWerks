package builder

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanCacheDirectivesValidAndDefaultPrivate(t *testing.T) {
	dir := t.TempDir()
	src := `package svc

//fw:cache ttl=5m tags=tasks,stats
func LoadTasks() []string {
	return auth.CurrentUser().Tasks
}

//fw:cache ttl=30s tags=catalog,featured public
func LoadCatalog() []string {
	return []string{"a", "b"}
}

//fw:cache ttl=1m private
func LoadPrefs() string {
	return getCookieValue()
}

// Ordinary function without directive.
func Helper() {}
`
	if err := os.WriteFile(filepath.Join(dir, "svc.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// Skipped files.
	if err := os.WriteFile(filepath.Join(dir, "svc_test.go"), []byte(`package svc
//fw:cache ttl=bad
func TestIgnore() {}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "exp.go"), []byte(`//go:build fwexp

package svc
//fw:cache ttl=bad
func IgnoredExp() {}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	dirs, diags, err := ScanCacheDirectives(dir)
	if err != nil {
		t.Fatalf("ScanCacheDirectives failed: %v", err)
	}
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics, got %+v", diags)
	}
	if len(dirs) != 3 {
		t.Fatalf("expected 3 directives, got %d: %+v", len(dirs), dirs)
	}

	if d := dirs[0]; d.FuncName != "LoadTasks" || d.TTL != 5*time.Minute || d.Scope != "private" || d.Public || len(d.Tags) != 2 || d.Tags[0] != "tasks" || d.Tags[1] != "stats" {
		t.Errorf("unexpected LoadTasks directive: %+v", d)
	}
	if d := dirs[1]; d.FuncName != "LoadCatalog" || d.TTL != 30*time.Second || d.Scope != "public" || !d.Public || len(d.Tags) != 2 {
		t.Errorf("unexpected LoadCatalog directive: %+v", d)
	}
	if d := dirs[2]; d.FuncName != "LoadPrefs" || d.TTL != time.Minute || d.Scope != "private" || d.Public {
		t.Errorf("unexpected LoadPrefs directive: %+v", d)
	}
}

func TestScanCacheDirectivesErrorsAndSEC5PublicAuth(t *testing.T) {
	dir := t.TempDir()
	src := `package svc

//fw:cache ttl=notaduration tags=ok
func BadTTL() {}

//fw:cache ttl=-5s tags=ok
func NegativeTTL() {}

//fw:cache ttl=10s tags=good,bad..tag,worse*tag
func BadTags() {}

//fw:cache ttl=1m public
func PublicUsesAuth() string {
	return auth.CurrentUser()
}

//fw:cache ttl=1m public
func PublicUsesSession(session string) string {
	return session
}

//fw:cache ttl=1m public
func PublicUsesCookie(r Req) string {
	return r.Cookie("sid")
}

//fw:cache ttl=1m public
func PublicUsesAuthHeader(r Req) string {
	return r.Header.Get("Authorization")
}

//fw:cache ttl=1m public private
func ConflictingScope() {}
`
	if err := os.WriteFile(filepath.Join(dir, "audit.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	dirs, diags, err := ScanCacheDirectives(dir)
	if err != nil {
		t.Fatalf("ScanCacheDirectives failed: %v", err)
	}
	if len(dirs) != 8 {
		t.Fatalf("expected 8 directives, got %d", len(dirs))
	}

	codeCounts := make(map[string]int)
	for _, d := range diags {
		codeCounts[d.Code]++
	}
	if codeCounts["FW-CACHE-INVALID-TTL"] != 2 {
		t.Errorf("expected 2 FW-CACHE-INVALID-TTL diagnostics, got %d (%+v)", codeCounts["FW-CACHE-INVALID-TTL"], diags)
	}
	if codeCounts["FW-CACHE-INVALID-TAG"] != 2 {
		t.Errorf("expected 2 FW-CACHE-INVALID-TAG diagnostics, got %d (%+v)", codeCounts["FW-CACHE-INVALID-TAG"], diags)
	}
	if codeCounts["FW-VET-CACHE-PUBLIC-AUTH"] != 4 {
		t.Errorf("expected 4 FW-VET-CACHE-PUBLIC-AUTH diagnostics, got %d (%+v)", codeCounts["FW-VET-CACHE-PUBLIC-AUTH"], diags)
	}
	if codeCounts["FW-CACHE-INVALID-SCOPE"] != 1 {
		t.Errorf("expected 1 FW-CACHE-INVALID-SCOPE diagnostic, got %d (%+v)", codeCounts["FW-CACHE-INVALID-SCOPE"], diags)
	}

	// Verify ConflictingScope fails closed to private.
	last := dirs[len(dirs)-1]
	if last.FuncName != "ConflictingScope" || last.Scope != "private" || last.Public {
		t.Errorf("expected ConflictingScope to fail closed to private, got %+v", last)
	}
}
