//go:build !js || !wasm

package app

import (
	"context"
	"html"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DiscoveredIsland describes an island boundary found in rendered SSR HTML.
type DiscoveredIsland struct {
	Name    string
	Trigger IslandTrigger
	Props   string
}

// MountIslands is a no-op DOM stub on non-Wasm targets, returning a safe
// idempotent dispose function bound cleanly to any rx.Owner in ctx.
//
// On js/wasm, (*App).Mount blocks, so call MountIslands before Mount or from
// a WithOnMount hook, never on the line after Mount.
func MountIslands(ctx context.Context, _ *IslandRegistry) (dispose func()) {
	if ctx == nil || ctx.Err() != nil {
		return func() {}
	}
	var (
		once        sync.Once
		childOwner  *rx.Owner
		parentOwner *rx.Owner
	)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		if o.Disposed() {
			return func() {}
		}
		parentOwner = o
		childOwner = parentOwner.NewChild()
	}
	return func() {
		once.Do(func() {
			if childOwner != nil {
				childOwner.Dispose()
			}
		})
	}
}

// RenderIslandSSR renders an Island wrapper and its ssrContent to HTML on native targets.
func RenderIslandSSR(
	ctx context.Context,
	name string,
	trigger IslandTrigger,
	props string,
	ssrContent h.Node,
) string {
	return RenderNodeSSR(ctx, Island(name, trigger, props, ssrContent), nil, nil, nil)
}

// DiscoverIslands scans rendered SSR HTML for elements carrying valid
// data-fw-island attributes and returns their normalized metadata and unescaped props.
func DiscoverIslands(rawHTML string) []DiscoveredIsland {
	if rawHTML == "" {
		return nil
	}
	var out []DiscoveredIsland
	n := len(rawHTML)
	for i := 0; i < n; {
		lt := strings.IndexByte(rawHTML[i:], '<')
		if lt < 0 {
			break
		}
		pos := i + lt
		if strings.HasPrefix(rawHTML[pos:], "<!--") {
			end := strings.Index(rawHTML[pos+4:], "-->")
			if end < 0 {
				break
			}
			i = pos + 4 + end + 3
			continue
		}
		if pos+1 >= n {
			break
		}
		next := rawHTML[pos+1]
		if next == '/' || next == '!' || next == '?' {
			gt := findTagEnd(rawHTML, pos+2)
			if gt < 0 {
				break
			}
			i = gt + 1
			continue
		}
		gt := findTagEnd(rawHTML, pos+1)
		if gt < 0 {
			break
		}
		tagContent := rawHTML[pos+1 : gt]
		if island, ok := parseIslandTagAttrs(tagContent); ok {
			out = append(out, island)
		}
		i = gt + 1
		if raw := rawTextTagName(tagContent); raw != "" {
			// Raw-text bodies are not markup: a JSON or JS string holding
			// <div data-fw-island=...> must not be reported as an island.
			i = skipRawTextBody(rawHTML, i, raw)
		}
	}
	return out
}

// rawTextTagName returns the lowercase tag name when tagContent opens an
// element whose body is raw text (script, style) or escapable raw text
// (textarea, title); otherwise it returns "".
func rawTextTagName(tagContent string) string {
	n := 0
	for n < len(tagContent) && !isHTMLSpace(tagContent[n]) && tagContent[n] != '/' {
		n++
	}
	switch name := strings.ToLower(tagContent[:n]); name {
	case "script", "style", "textarea", "title":
		return name
	}
	return ""
}

// skipRawTextBody returns the index just past the matching close tag of a
// raw-text element, or len(s) when the element is never closed.
func skipRawTextBody(s string, from int, name string) int {
	close := "</" + name
	for i := from; i < len(s); {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			return len(s)
		}
		pos := i + j
		if len(s)-pos >= len(close) && strings.EqualFold(s[pos:pos+len(close)], close) && isRawTextCloseBoundary(s, pos+len(close)) {
			if end := findTagEnd(s, pos+len(close)); end >= 0 {
				return end + 1
			}
			return len(s)
		}
		i = pos + 1
	}
	return len(s)
}

func findTagEnd(s string, start int) int {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

func parseIslandTagAttrs(tagContent string) (DiscoveredIsland, bool) {
	i := 0
	n := len(tagContent)
	// Skip tag name.
	for i < n && !isHTMLSpace(tagContent[i]) && tagContent[i] != '/' {
		i++
	}
	var (
		name    string
		hasName bool
		trigger string
		props   string
	)
	for i < n {
		for i < n && (isHTMLSpace(tagContent[i]) || tagContent[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !isHTMLSpace(tagContent[i]) && tagContent[i] != '=' && tagContent[i] != '/' {
			i++
		}
		attrName := strings.ToLower(tagContent[nameStart:i])
		for i < n && isHTMLSpace(tagContent[i]) {
			i++
		}
		var attrVal string
		if i < n && tagContent[i] == '=' {
			i++
			for i < n && isHTMLSpace(tagContent[i]) {
				i++
			}
			if i < n && (tagContent[i] == '"' || tagContent[i] == '\'') {
				q := tagContent[i]
				i++
				valStart := i
				for i < n && tagContent[i] != q {
					i++
				}
				attrVal = tagContent[valStart:i]
				if i < n && tagContent[i] == q {
					i++
				}
			} else {
				valStart := i
				for i < n && !isHTMLSpace(tagContent[i]) && tagContent[i] != '/' {
					i++
				}
				attrVal = tagContent[valStart:i]
			}
		}
		switch attrName {
		case IslandAttrName:
			name = html.UnescapeString(attrVal)
			hasName = true
		case IslandAttrTrigger:
			trigger = html.UnescapeString(attrVal)
		case IslandAttrProps:
			props = capIslandProps(html.UnescapeString(attrVal))
		}
	}
	if !hasName || !IsValidIslandName(name) {
		return DiscoveredIsland{}, false
	}
	return DiscoveredIsland{
		Name:    name,
		Trigger: normalizeIslandTrigger(IslandTrigger(trigger)),
		Props:   props,
	}, true
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

// isRawTextCloseBoundary reports whether the byte at i ends a close-tag name,
// so "</scriptx" is not mistaken for "</script".
func isRawTextCloseBoundary(s string, i int) bool {
	return i >= len(s) || s[i] == '>' || s[i] == '/' || isHTMLSpace(s[i])
}
