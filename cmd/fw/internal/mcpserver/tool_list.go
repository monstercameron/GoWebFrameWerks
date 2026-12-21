package mcpserver

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// CanonicalToolList renders the result of tools/list as the indented JSON of its
// tool names and input schemas, sorted by name. The golden file of the MCP
// surface holds this form, so a changed tool is a readable diff.
func CanonicalToolList(result []byte) ([]byte, error) {
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, err
	}
	slices.SortFunc(list.Tools, func(a, b struct {
		Name        string         `json:"name"`
		InputSchema map[string]any `json:"inputSchema"`
	}) int {
		return strings.Compare(a.Name, b.Name)
	})
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(list.Tools); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
