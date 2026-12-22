package mcpserver

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// debugSkillNames are the agent loop skills that name MCP tools in their text.
var debugSkillNames = []string{"debug-a-page", "test-a-change"}

var reFWToolMention = regexp.MustCompile(`\bfw_[a-z][a-z0-9_]*\b`)

// TestDebugSkillsNameOnlyRegisteredTools fails when a skill names an fw_* tool
// that the registry does not serve, so the skill text cannot drift from the tools.
func TestDebugSkillsNameOnlyRegisteredTools(t *testing.T) {
	root := repoRootFromMCPTest(t)
	srv, _ := newSkillsTestServer(t, root)

	for _, name := range debugSkillNames {
		raw, err := os.ReadFile(filepath.Join(root, "skills", name, "SKILL.md"))
		if err != nil {
			t.Fatalf("read skill %s: %v", name, err)
		}
		seen := map[string]bool{}
		for _, m := range reFWToolMention.FindAllString(string(raw), -1) {
			seen[m] = true
		}
		if len(seen) == 0 {
			t.Fatalf("skill %s names no fw_* tools", name)
		}
		var names []string
		for m := range seen {
			names = append(names, m)
		}
		sort.Strings(names)
		for _, m := range names {
			if _, ok := srv.tools[m]; !ok {
				t.Errorf("skill %s names %s, which is not in the tool registry", name, m)
			}
		}
	}
}

// TestDebugSkillsServedAndListed checks fw_skills_list and fw_skill_read see both skills.
func TestDebugSkillsServedAndListed(t *testing.T) {
	_, h := newSkillsTestServer(t, repoRootFromMCPTest(t))

	resp, env := callSkillsTool(t, h, 1, "fw_skills_list", map[string]any{})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_skills_list failed: resp=%+v env=%+v", resp, env)
	}
	found := map[string]bool{}
	for _, item := range env["data"].(map[string]any)["skills"].([]any) {
		found[item.(map[string]any)["name"].(string)] = true
	}
	for _, name := range debugSkillNames {
		if !found[name] {
			t.Errorf("fw_skills_list missing %q", name)
		}
		resp, env = callSkillsTool(t, h, 2, "fw_skill_read", map[string]any{"name": name})
		if resp.Error != nil || env["ok"] != true {
			t.Fatalf("fw_skill_read %s failed: resp=%+v env=%+v", name, resp, env)
		}
		content, _ := env["data"].(map[string]any)["content"].(string)
		if !strings.Contains(content, "name: "+name) {
			t.Errorf("fw_skill_read %s: frontmatter name missing", name)
		}
	}
}

// TestDebugPromptsForSkills checks that each skill has an MCP prompt that points at it.
func TestDebugPromptsForSkills(t *testing.T) {
	want := map[string]string{
		"fw/debug-a-page":  "debug-a-page",
		"fw/test-a-change": "test-a-change",
	}
	got := map[string]bool{}
	for _, p := range listPrompts() {
		got[p.Name] = true
	}
	for prompt, skill := range want {
		if !got[prompt] {
			t.Fatalf("prompts/list missing %s", prompt)
		}
		res, rpcErr := getPrompt(prompt, map[string]string{})
		if rpcErr != nil {
			t.Fatalf("getPrompt(%s): %+v", prompt, rpcErr)
		}
		msgs := res.(map[string]any)["messages"].([]map[string]any)
		text := msgs[0]["content"].(map[string]any)["text"].(string)
		if !strings.Contains(text, "fw_skill_read {name: \\\""+skill+"\\\"}") && !strings.Contains(text, skill) {
			t.Errorf("prompt %s does not point at skill %s: %q", prompt, skill, text)
		}
	}
}
