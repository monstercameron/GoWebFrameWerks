package delve

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// LaunchName is the configuration name fw writes into launch.json; a rerun
// replaces the entry with this name and leaves every other one alone.
func LaunchName(p *Plan) string {
	return "fw debug: " + p.Description
}

// LaunchConfig returns the VS Code Go launch configuration that debugs plan.
func LaunchConfig(p *Plan) map[string]any {
	program := "${workspaceFolder}"
	if p.Pkg != "" && p.Pkg != "." {
		program += "/" + p.Pkg
	}
	cfg := map[string]any{
		"name":    LaunchName(p),
		"type":    "go",
		"request": "launch",
		"mode":    "test",
		"program": program,
	}
	if len(p.ProgramArgs) > 0 {
		cfg["args"] = p.ProgramArgs
	}
	return cfg
}

// MergeLaunchJSON adds cfg to the contents of a .vscode/launch.json (empty
// means a new file) and returns the new contents. A configuration with the same
// name is replaced; every other configuration and every other top-level key is
// kept as it was. A file with comments is refused instead of rewritten, because
// rewriting would silently drop them.
func MergeLaunchJSON(existing []byte, cfg map[string]any) ([]byte, error) {
	name, _ := cfg["name"].(string)
	entry, err := json.Marshal(cfg)
	if err != nil {
		return nil, errorf(CodeVSCode, err, "encode launch configuration: %v", err)
	}
	if len(bytes.TrimSpace(existing)) == 0 {
		return indentJSON(map[string]json.RawMessage{
			"version":        json.RawMessage(`"0.2.0"`),
			"configurations": mustRaw([]json.RawMessage{entry}),
		}, []string{"version", "configurations"})
	}
	clean, hadComments := stripJSONC(existing)
	if hadComments {
		pretty, _ := json.MarshalIndent(cfg, "", "\t")
		return nil, errorf(CodeVSCode, nil, "launch.json contains comments and fw would drop them if it rewrote the file; add this configuration to its configurations array by hand:\n%s", pretty)
	}
	keys, fields, err := decodeObject(clean)
	if err != nil {
		return nil, errorf(CodeVSCode, err, "launch.json is not a JSON object: %v", err)
	}
	var configs []json.RawMessage
	if raw, ok := fields["configurations"]; ok {
		if err := json.Unmarshal(raw, &configs); err != nil {
			return nil, errorf(CodeVSCode, err, "launch.json configurations is not an array: %v", err)
		}
	} else {
		keys = append(keys, "configurations")
	}
	replaced := false
	for i, c := range configs {
		var probe struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(c, &probe) == nil && probe.Name == name {
			configs[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		configs = append(configs, entry)
	}
	fields["configurations"] = mustRaw(configs)
	if _, ok := fields["version"]; !ok {
		fields["version"] = json.RawMessage(`"0.2.0"`)
		keys = append([]string{"version"}, keys...)
	}
	return indentJSON(fields, keys)
}

func mustRaw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // marshaling RawMessage slices cannot fail
	}
	return b
}

// decodeObject reads a JSON object keeping the order of its keys.
func decodeObject(data []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, errors.New("top level is not an object")
	}
	var keys []string
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, _ := kt.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, nil, err
		}
		if _, dup := fields[key]; !dup {
			keys = append(keys, key)
		}
		fields[key] = raw
	}
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, errors.New("unexpected data after the top-level object")
	}
	return keys, fields, nil
}

func indentJSON(fields map[string]json.RawMessage, keys []string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(",")
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteString(":")
		b.Write(fields[k])
	}
	b.WriteString("}")
	var out bytes.Buffer
	if err := json.Indent(&out, b.Bytes(), "", "\t"); err != nil {
		return nil, errorf(CodeVSCode, err, "format launch.json: %v", err)
	}
	out.WriteString("\n")
	return out.Bytes(), nil
}

// stripJSONC removes comments and trailing commas from JSONC text and reports
// whether it found a comment.
func stripJSONC(in []byte) ([]byte, bool) {
	out := make([]byte, 0, len(in))
	hadComments := false
	inString := false
	for i := 0; i < len(in); i++ {
		c := in[i]
		if inString {
			out = append(out, c)
			switch c {
			case '\\':
				if i+1 < len(in) {
					i++
					out = append(out, in[i])
				}
			case '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(in) && in[i+1] == '/':
			hadComments = true
			for i < len(in) && in[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(in) && in[i+1] == '*':
			hadComments = true
			i += 2
			for i+1 < len(in) && !(in[i] == '*' && in[i+1] == '/') {
				i++
			}
			i++
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return dropTrailingCommas(out), hadComments
}

// dropTrailingCommas removes a comma that is followed, ignoring white space, by
// a closing bracket or brace.
func dropTrailingCommas(in []byte) []byte {
	out := make([]byte, 0, len(in))
	inString := false
	for i := 0; i < len(in); i++ {
		c := in[i]
		if inString {
			out = append(out, c)
			switch c {
			case '\\':
				if i+1 < len(in) {
					i++
					out = append(out, in[i])
				}
			case '"':
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
		}
		if c == ',' {
			j := i + 1
			for j < len(in) && strings.IndexByte(" \t\r\n", in[j]) >= 0 {
				j++
			}
			if j < len(in) && (in[j] == ']' || in[j] == '}') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
