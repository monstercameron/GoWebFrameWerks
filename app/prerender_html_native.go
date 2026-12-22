//go:build !js || !wasm

package app

import (
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"
)

// finalizeStaticHTML removes the temporary nonce from a rendered document. An
// inline script that carried it loses the attribute and is allowed by the
// returned script hash. A style element keeps a nonce, the build's, and its
// hash is returned too. notes names external scripts that relied on the nonce.
func finalizeStaticHTML(doc, nonce, styleNonce string) (out string, scripts, styles, notes []string) {
	doc = strings.ReplaceAll(doc, "\r\n", "\n")
	attr := ` nonce="` + nonce + `"`
	var b strings.Builder
	b.Grow(len(doc))
	for {
		at := strings.Index(doc, attr)
		if at < 0 {
			break
		}
		open := strings.LastIndexByte(doc[:at], '<')
		if open < 0 {
			break
		}
		end := tagEnd(doc, open)
		if end < 0 {
			break
		}
		tag := doc[open:end]
		name, _, _ := strings.Cut(strings.TrimSuffix(tag[1:], ">"), " ")
		name = strings.ToLower(name)
		replacement := ""
		if name == "style" {
			replacement = ` nonce="` + styleNonce + `"`
		}
		b.WriteString(doc[:at])
		b.WriteString(replacement)
		b.WriteString(doc[at+len(attr) : end])
		rest := doc[end:]
		if name == "script" || name == "style" {
			if stop := indexFold(rest, "</"+name); stop >= 0 {
				body := rest[:stop]
				switch {
				case name == "style":
					styles = appendUnique(styles, cspHash(body))
				case strings.Contains(tag, ` src="`):
					if !strings.Contains(tag, ` src="/`) {
						notes = append(notes, "an external script relied on the nonce; add its origin with app.CSP")
					}
				case executableScript(tag):
					scripts = appendUnique(scripts, cspHash(body))
				}
				b.WriteString(body)
				rest = rest[stop:]
			}
		}
		doc = rest
	}
	b.WriteString(doc)
	// A document that copied the nonce elsewhere must not differ per export.
	return strings.ReplaceAll(b.String(), nonce, styleNonce), scripts, styles, notes
}

// tagEnd returns the index just past the ">" that closes the tag opening at
// open, or -1. Quoted attribute values may hold ">".
func tagEnd(s string, open int) int {
	var quote byte
	for i := open; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1
		}
	}
	return -1
}

func indexFold(s, lowerNeedle string) int {
	for i := 0; i+len(lowerNeedle) <= len(s); i++ {
		if equalFoldASCII(s[i:i+len(lowerNeedle)], lowerNeedle) {
			return i
		}
	}
	return -1
}

// executableScript reports whether CSP applies to the script: data blocks such
// as application/json never execute.
func executableScript(tag string) bool {
	_, after, ok := strings.Cut(tag, ` type="`)
	if !ok {
		return true
	}
	kind, _, _ := strings.Cut(after, `"`)
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "text/javascript", "application/javascript", "module", "importmap", "speculationrules":
		return true
	}
	return false
}

func cspHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func appendUnique(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}
