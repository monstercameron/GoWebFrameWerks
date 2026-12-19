//go:build !js || !wasm

package app

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

func sanitizeRequestIDIfValid(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRequestIDLen {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return s
}

func resolveRequestID(r *http.Request) string {
	if r != nil {
		if id := sanitizeRequestIDIfValid(r.Header.Get(HeaderFWRequestID)); id != "" {
			return id
		}
		if id := RequestIDFromContext(r.Context()); id != "" {
			return id
		}
	}
	return newRequestID()
}

type symbolMapPayload struct {
	Functions map[int]string `json:"functions"`
}

func parseSymbolMapJSON(raw []byte) (map[int]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var sm symbolMapPayload
	if err := json.Unmarshal(raw, &sm); err != nil {
		return nil, err
	}
	if len(sm.Functions) == 0 {
		return nil, nil
	}
	return sm.Functions, nil
}

func symbolicateStack(stack string, symMap map[int]string) string {
	if stack == "" || len(symMap) == 0 {
		return ""
	}
	const prefix = "wasm-function["
	if !strings.Contains(stack, prefix) {
		return stack
	}
	var b strings.Builder
	b.Grow(len(stack) + 64)
	rem := stack
	for {
		idx := strings.Index(rem, prefix)
		if idx < 0 {
			b.WriteString(rem)
			return b.String()
		}
		numStart := idx + len(prefix)
		endRel := strings.IndexByte(rem[numStart:], ']')
		if endRel <= 0 {
			b.WriteString(rem[:numStart])
			rem = rem[numStart:]
			continue
		}
		numStr := rem[numStart : numStart+endRel]
		fnIdx, err := strconv.Atoi(numStr)
		if err != nil {
			b.WriteString(rem[:numStart+endRel+1])
			rem = rem[numStart+endRel+1:]
			continue
		}
		name, ok := symMap[fnIdx]
		if !ok || name == "" {
			b.WriteString(rem[:numStart+endRel+1])
			rem = rem[numStart+endRel+1:]
			continue
		}
		b.WriteString(rem[:idx])
		b.WriteString(name)
		rem = rem[numStart+endRel+1:]
	}
}
