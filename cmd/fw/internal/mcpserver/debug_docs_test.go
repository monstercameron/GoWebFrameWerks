package mcpserver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// debugDocPages are the docs that must list every debugging tool with one example call.
var debugDocPages = []string{"docs/14-devtools-and-debugging.md", "docs/07-cli-mcp-testing-security.md"}

// skillOnlyTools are named in the skills but are session plumbing, not debugging tools.
var skillOnlyTools = map[string]bool{
	"fw_lease_acquire": true, "fw_lease_release": true,
	"fw_job_status": true, "fw_job_cancel": true,
	"fw_skill_read": true, "fw_skills_list": true,
}

var reDocExample = regexp.MustCompile("`(\\{\"name\":\"fw_[^`]*\\})`")

// TestDebugDocsExamplesMatchSchemas validates every example call in the debugging
// docs against its tool's input schema, and requires each debugging tool to have one
// example in each doc page.
func TestDebugDocsExamplesMatchSchemas(t *testing.T) {
	root := repoRootFromMCPTest(t)
	srv, _ := newSkillsTestServer(t, root)

	debugTools := map[string]bool{}
	for _, skill := range debugSkillNames {
		raw, err := os.ReadFile(filepath.Join(root, "skills", skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range reFWToolMention.FindAllString(string(raw), -1) {
			if !skillOnlyTools[m] {
				debugTools[m] = true
			}
		}
	}

	for _, page := range debugDocPages {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(page)))
		if err != nil {
			t.Fatalf("read %s: %v", page, err)
		}
		examples := map[string]int{}
		for _, match := range reDocExample.FindAllStringSubmatch(string(raw), -1) {
			var call struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			if err := json.Unmarshal([]byte(match[1]), &call); err != nil {
				t.Errorf("%s: example %s is not JSON: %v", page, match[1], err)
				continue
			}
			td, ok := srv.tools[call.Name]
			if !ok {
				t.Errorf("%s: example names %s, which is not in the tool registry", page, call.Name)
				continue
			}
			for _, problem := range validateToolArgs(td.InputSchema, call.Arguments) {
				t.Errorf("%s: example for %s: %s", page, call.Name, problem)
			}
			examples[call.Name]++
		}

		var missing []string
		for name := range debugTools {
			if examples[name] == 0 {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			t.Errorf("%s has no example call for: %s", page, strings.Join(missing, ", "))
		}
	}
}

// validateToolArgs checks args against a JSON-Schema subset: object properties
// (unknown names rejected), required, type, enum, and array items. Returns problems.
func validateToolArgs(schema map[string]any, args map[string]any) []string {
	raw, err := json.Marshal(schema)
	if err != nil {
		return []string{"schema is not JSON: " + err.Error()}
	}
	var s any
	if err := json.Unmarshal(raw, &s); err != nil {
		return []string{"schema is not JSON: " + err.Error()}
	}
	var problems []string
	validateValue(s, args, "arguments", &problems)
	return problems
}

func validateValue(schema any, v any, path string, problems *[]string) {
	sm, ok := schema.(map[string]any)
	if !ok {
		return
	}
	if enum, ok := sm["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			if fmt.Sprint(e) == fmt.Sprint(v) {
				found = true
			}
		}
		if !found {
			*problems = append(*problems, fmt.Sprintf("%s = %v is not one of %v", path, v, enum))
			return
		}
	}
	typ, _ := sm["type"].(string)
	switch typ {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s must be an object", path))
			return
		}
		props, hasProps := sm["properties"].(map[string]any)
		if req, ok := sm["required"].([]any); ok {
			for _, r := range req {
				if _, present := obj[fmt.Sprint(r)]; !present {
					*problems = append(*problems, fmt.Sprintf("%s is missing required %q", path, r))
				}
			}
		}
		for k, val := range obj {
			ps, known := props[k]
			if !hasProps {
				// An object schema without declared properties accepts any keys.
				continue
			}
			if !known {
				*problems = append(*problems, fmt.Sprintf("%s has unknown property %q", path, k))
				continue
			}
			validateValue(ps, val, path+"."+k, problems)
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s must be an array", path))
			return
		}
		for i, item := range arr {
			validateValue(sm["items"], item, fmt.Sprintf("%s[%d]", path, i), problems)
		}
	case "string":
		if _, ok := v.(string); !ok {
			*problems = append(*problems, fmt.Sprintf("%s must be a string", path))
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			*problems = append(*problems, fmt.Sprintf("%s must be a boolean", path))
		}
	case "integer":
		f, ok := v.(float64)
		if !ok || f != float64(int64(f)) {
			*problems = append(*problems, fmt.Sprintf("%s must be an integer", path))
		}
	case "number":
		if _, ok := v.(float64); !ok {
			*problems = append(*problems, fmt.Sprintf("%s must be a number", path))
		}
	}
}
