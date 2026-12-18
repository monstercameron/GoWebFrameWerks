package mcpserver

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newSkillsTestServer(t *testing.T, projectDir string) (*Server, http.Handler) {
	t.Helper()
	srv := New(Options{
		ProjectDir: projectDir,
		MCPToken:   "skills-test-token",
	})
	return srv, srv.HTTPHandler()
}

func callSkillsTool(t *testing.T, h http.Handler, id int, toolName string, args map[string]any) (rpcResponse, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer skills-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%s HTTP status got %d, want 200 (body=%s)", toolName, rec.Code, rec.Body.String())
	}
	return decodeToolEnvelope(t, rec)
}

func TestSkillsToolsRegisteredReadOnly(t *testing.T) {
	srv, h := newSkillsTestServer(t, repoRootFromMCPTest(t))

	for _, name := range []string{"fw_skills_list", "fw_skill_read"} {
		td, ok := srv.tools[name]
		if !ok {
			t.Fatalf("missing registered tool %s", name)
		}
		if td.Mutates {
			t.Fatalf("tool %s must be read-only (Mutates=false)", name)
		}
	}

	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer skills-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list HTTP status got %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, name := range []string{"fw_skills_list", "fw_skill_read"} {
		if !strings.Contains(body, `"`+name+`"`) {
			t.Fatalf("tools/list missing %s", name)
		}
	}
}

func TestSkillsRepoDiscoveryAndRead(t *testing.T) {
	_, h := newSkillsTestServer(t, repoRootFromMCPTest(t))

	resp, env := callSkillsTool(t, h, 1, "fw_skills_list", map[string]any{})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_skills_list failed: resp=%+v env=%+v", resp, env)
	}
	data := env["data"].(map[string]any)
	rawSkills := data["skills"].([]any)

	found := make(map[string]map[string]any, len(rawSkills))
	for _, item := range rawSkills {
		m := item.(map[string]any)
		name, _ := m["name"].(string)
		found[name] = m
	}

	wantSkills := []string{
		"upgrade-v1.2-to-v1.3",
		"adopt-derived-list",
		"adopt-typed-forms",
		"adopt-cache-components",
		"adopt-instant-nav",
	}
	for _, name := range wantSkills {
		entry, ok := found[name]
		if !ok {
			t.Fatalf("fw_skills_list missing expected skill %q (got keys: %+v)", name, found)
		}
		if desc, _ := entry["description"].(string); desc == "" {
			t.Fatalf("skill %q has empty description", name)
		}
		wantPath := "skills/" + name + "/SKILL.md"
		if gotPath, _ := entry["path"].(string); gotPath != wantPath {
			t.Fatalf("skill %q path = %q, want %q", name, gotPath, wantPath)
		}
	}

	// Read a real skill without any write lease.
	resp, env = callSkillsTool(t, h, 2, "fw_skill_read", map[string]any{"name": "adopt-derived-list"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_skill_read adopt-derived-list failed: resp=%+v env=%+v", resp, env)
	}
	if rev, _ := env["revision"].(string); !strings.HasPrefix(rev, "sha256:") {
		t.Fatalf("expected sha256 revision, got %q", rev)
	}
	doc := env["data"].(map[string]any)
	if doc["name"] != "adopt-derived-list" {
		t.Fatalf("doc.name = %v, want adopt-derived-list", doc["name"])
	}
	if doc["path"] != "skills/adopt-derived-list/SKILL.md" {
		t.Fatalf("doc.path = %v, want skills/adopt-derived-list/SKILL.md", doc["path"])
	}
	content, _ := doc["content"].(string)
	if !strings.Contains(content, "NewDerivedListWithState") || !strings.Contains(content, "rx.Reconcile") {
		t.Fatalf("unexpected adopt-derived-list content")
	}
}

func TestSkillsReadInvalidAndTraversalRejected(t *testing.T) {
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "skills", "good-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillContent := "---\nname: good-skill\ndescription: \"Valid test skill\"\nversion: \"1.3.0\"\n---\n\n# Good Skill\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, h := newSkillsTestServer(t, dir)

	// Valid read works.
	resp, env := callSkillsTool(t, h, 1, "fw_skill_read", map[string]any{"name": "good-skill"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("expected valid read of good-skill, got resp=%+v env=%+v", resp, env)
	}
	if env["data"].(map[string]any)["description"] != "Valid test skill" {
		t.Fatalf("expected stripped quotes description, got %+v", env["data"])
	}

	badNames := []string{
		"",
		"..",
		"../secret.txt",
		"../../etc/passwd",
		`..\secret.txt`,
		"good-skill/../../secret.txt",
		"good-skill/SKILL.md",
		".hidden",
		"unknown-skill",
		"bad name",
	}
	for i, bad := range badNames {
		resp, _ := callSkillsTool(t, h, 10+i, "fw_skill_read", map[string]any{"name": bad})
		if resp.Error == nil {
			t.Fatalf("expected JSON-RPC error for invalid skill name %q, got nil", bad)
		}
		if resp.Error.Code != CodeInvalidParams {
			t.Fatalf("skill name %q error code = %d, want %d (msg=%q)", bad, resp.Error.Code, CodeInvalidParams, resp.Error.Message)
		}
	}
}

func TestSkillsListEmptyWhenDirMissing(t *testing.T) {
	_, h := newSkillsTestServer(t, t.TempDir())
	resp, env := callSkillsTool(t, h, 1, "fw_skills_list", map[string]any{})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_skills_list on empty dir failed: resp=%+v env=%+v", resp, env)
	}
	skills := env["data"].(map[string]any)["skills"].([]any)
	if len(skills) != 0 {
		t.Fatalf("expected 0 skills, got %d", len(skills))
	}
}

func TestSkillsSymlinkRejected(t *testing.T) {
	dir := t.TempDir()
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "SKILL.md"), []byte("---\nname: evil\ndescription: escaped\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsRoot := filepath.Join(dir, "skills")
	if err := os.MkdirAll(skillsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(skillsRoot, "evil")
	if err := os.Symlink(outsideDir, linkPath); err != nil {
		t.Skipf("symlink creation unavailable on this host: %v", err)
	}

	_, h := newSkillsTestServer(t, dir)

	resp, env := callSkillsTool(t, h, 1, "fw_skills_list", map[string]any{})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_skills_list failed: resp=%+v env=%+v", resp, env)
	}
	if skills := env["data"].(map[string]any)["skills"].([]any); len(skills) != 0 {
		t.Fatalf("expected symlinked skill to be excluded from list, got %+v", skills)
	}

	resp, _ = callSkillsTool(t, h, 2, "fw_skill_read", map[string]any{"name": "evil"})
	if resp.Error == nil || resp.Error.Code != CodeInvalidParams {
		t.Fatalf("expected CodeInvalidParams for symlinked skill, got %+v", resp.Error)
	}
}

func TestParseSkillFrontmatter(t *testing.T) {
	raw := "---\r\nname: 'demo'\r\n# comment\r\ndescription: \"Hello: world\"\r\nversion: \"1.3.0\"\r\n---\r\n\r\n# Body\n"
	name, desc := parseSkillFrontmatter(raw)
	if name != "demo" || desc != "Hello: world" {
		t.Fatalf("parseSkillFrontmatter got (%q, %q), want (%q, %q)", name, desc, "demo", "Hello: world")
	}
}
