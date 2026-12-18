package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var reValidSkillName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type skillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

type skillDocument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Content     string `json:"content"`
}

// registerSkillTools registers read-only agent adoption skill discovery tools:
// fw_skills_list and fw_skill_read. Neither tool requires a write lease.
func (s *Server) registerSkillTools() {
	s.registerTool(toolDef{
		Name:        "fw_skills_list",
		Description: "List GoWebFrameWerks agent adoption skills discovered from skills/*/SKILL.md with frontmatter metadata",
		InputSchema: objSchema(map[string]any{}),
		Handler:     s.handleFWSkillsList,
	})

	s.registerTool(toolDef{
		Name:        "fw_skill_read",
		Description: "Read the full SKILL.md content for a named GoWebFrameWerks agent skill under skills/<name>/SKILL.md",
		InputSchema: objSchema(map[string]any{
			"name": strProp("Skill directory name under skills/ (e.g. upgrade-v1.2-to-v1.3, adopt-derived-list)"),
		}, "name"),
		Handler: s.handleFWSkillRead,
	})
}

func (s *Server) handleFWSkillsList(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
	skills, err := s.discoverSkills()
	if err != nil {
		return toolErr("FW-MCP-SKILLS-LIST", err.Error(), "Ensure skills/ is a regular directory inside the project directory.", false, nil), nil
	}
	return toolOK("", map[string]any{
		"skills": skills,
	}), nil
}

func (s *Server) handleFWSkillRead(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
	name := strings.TrimSpace(strArg(args, "name"))
	if !isSafeSkillName(name) {
		return mcpToolCallResult{}, &rpcError{
			Code:    CodeInvalidParams,
			Message: fmt.Sprintf("invalid skill name %q", name),
		}
	}

	doc, raw, err := s.readSkillByName(name)
	if err != nil {
		return mcpToolCallResult{}, &rpcError{
			Code:    CodeInvalidParams,
			Message: err.Error(),
		}
	}
	return toolOK(sha256Revision(raw), doc), nil
}

func isSafeSkillName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsRune(name, 0) || strings.Contains(name, "..") {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	return reValidSkillName.MatchString(name)
}

func (s *Server) skillsDirReal() (string, bool, error) {
	baseAbs, err := filepath.Abs(s.effectiveProjectDir())
	if err != nil {
		return "", false, err
	}
	baseReal, err := evalPathWithSymlinks(baseAbs)
	if err != nil {
		return "", false, err
	}
	skillsPath := filepath.Join(baseAbs, "skills")
	info, err := os.Lstat(skillsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", false, fmt.Errorf("skills directory must not be a symlink")
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("skills path is not a directory")
	}
	skillsReal, err := evalPathWithSymlinks(skillsPath)
	if err != nil {
		return "", false, err
	}
	rel, err := filepath.Rel(baseReal, skillsReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false, fmt.Errorf("skills directory escapes project directory")
	}
	return skillsReal, true, nil
}

func (s *Server) discoverSkills() ([]skillSummary, error) {
	skillsDir, exists, err := s.skillsDirReal()
	if err != nil {
		return nil, err
	}
	if !exists {
		return []skillSummary{}, nil
	}

	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return nil, err
	}

	skills := make([]skillSummary, 0, len(entries))
	for _, e := range entries {
		dirName := e.Name()
		if !isSafeSkillName(dirName) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
			continue
		}
		raw, ok, err := readContainedSkillFile(skillsDir, dirName)
		if err != nil || !ok {
			continue
		}
		metaName, desc := parseSkillFrontmatter(string(raw))
		if metaName == "" {
			metaName = dirName
		}
		skills = append(skills, skillSummary{
			Name:        metaName,
			Description: desc,
			Path:        "skills/" + dirName + "/SKILL.md",
		})
	}

	sort.Slice(skills, func(i, j int) bool {
		return skills[i].Name < skills[j].Name
	})
	return skills, nil
}

func (s *Server) readSkillByName(name string) (skillDocument, []byte, error) {
	skillsDir, exists, err := s.skillsDirReal()
	if err != nil {
		return skillDocument{}, nil, err
	}
	if !exists {
		return skillDocument{}, nil, fmt.Errorf("skill %q not found", name)
	}

	// Fast path: directory name matches requested skill name directly.
	if raw, ok, err := readContainedSkillFile(skillsDir, name); err != nil {
		return skillDocument{}, nil, fmt.Errorf("skill %q rejected: %w", name, err)
	} else if ok {
		metaName, desc := parseSkillFrontmatter(string(raw))
		if metaName == "" {
			metaName = name
		}
		return skillDocument{
			Name:        metaName,
			Description: desc,
			Path:        "skills/" + name + "/SKILL.md",
			Content:     string(raw),
		}, raw, nil
	}

	// Fallback: match YAML frontmatter name across discovered regular skill directories.
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return skillDocument{}, nil, fmt.Errorf("skill %q not found", name)
	}
	for _, e := range entries {
		dirName := e.Name()
		if !isSafeSkillName(dirName) || e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
			continue
		}
		raw, ok, err := readContainedSkillFile(skillsDir, dirName)
		if err != nil || !ok {
			continue
		}
		metaName, desc := parseSkillFrontmatter(string(raw))
		if metaName == name {
			return skillDocument{
				Name:        metaName,
				Description: desc,
				Path:        "skills/" + dirName + "/SKILL.md",
				Content:     string(raw),
			}, raw, nil
		}
	}

	return skillDocument{}, nil, fmt.Errorf("skill %q not found", name)
}

func readContainedSkillFile(skillsDir, dirName string) ([]byte, bool, error) {
	if !isSafeSkillName(dirName) {
		return nil, false, fmt.Errorf("invalid skill directory name %q", dirName)
	}

	skillDirPath := filepath.Join(skillsDir, dirName)
	dirInfo, err := os.Lstat(skillDirPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("skill directory %q must not be a symlink", dirName)
	}
	if !dirInfo.IsDir() {
		return nil, false, nil
	}

	skillFilePath := filepath.Join(skillDirPath, "SKILL.md")
	fileInfo, err := os.Lstat(skillFilePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("SKILL.md for %q must not be a symlink", dirName)
	}
	if !fileInfo.Mode().IsRegular() {
		return nil, false, fmt.Errorf("SKILL.md for %q must be a regular file", dirName)
	}

	fileReal, err := evalPathWithSymlinks(skillFilePath)
	if err != nil {
		return nil, false, err
	}
	rel, err := filepath.Rel(skillsDir, fileReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, false, fmt.Errorf("skill path escapes skills directory")
	}

	root, err := os.OpenRoot(skillsDir)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = root.Close() }()

	raw, err := fs.ReadFile(root.FS(), dirName+"/SKILL.md")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return raw, true, nil
}

func parseSkillFrontmatter(content string) (name, description string) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", ""
	}
	rest := normalized[len("---\n"):]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - len("\n---")
		} else {
			return "", ""
		}
	}
	block := rest[:endIdx]
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = stripYAMLQuotes(strings.TrimSpace(val))
		switch key {
		case "name":
			name = val
		case "description":
			description = val
		}
	}
	return name, description
}

func stripYAMLQuotes(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
