package devserver

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// This file joins CSS as the browser holds it with the page's dev class map,
// __FW_DEVTOOLS__.styleSources(), to name the Go code behind a class or rule.

// styleSourcesExpr reads the class map; it is null without -tags fwdev.
const styleSourcesExpr = `(function(){
  var dt = window.__FW_DEVTOOLS__;
  return dt && typeof dt.styleSources === "function" ? dt.styleSources() || [] : null;
})()`

const noClassMapNote = "the page has no dev class map, so no Go sources: build the app with -tags fwdev (fw dev does this)"

// devStyle is one entry of the class map (devhook.StyleMeta).
type devStyle struct {
	Class    string            `json:"class"`
	Layer    string            `json:"layer"`
	Selector string            `json:"selector"`
	Media    string            `json:"media"`
	Decls    map[string]string `json:"decls"`
	Parts    []string          `json:"parts"`
	File     string            `json:"file"`
	Line     int               `json:"line"`
	Func     string            `json:"func"`
}

var (
	classInSelector = regexp.MustCompile(`\.(-?[A-Za-z_][A-Za-z0-9_-]*)`)
	// declaredName matches the identifier a source line assigns to.
	declaredName = regexp.MustCompile(`^\s*(?:var\s+)?([A-Za-z_]\w*)(?:\s+[\w.\[\]*]+)?\s*(?::=|=[^=]|:)`)
)

// styleMap indexes the class map and turns its file paths into project ones.
type styleMap struct {
	classes map[string]devStyle
	globals []devStyle
	root    string
	files   map[string][]string
}

func newStyleMap(entries []devStyle, projectDir string) *styleMap {
	m := &styleMap{classes: map[string]devStyle{}, files: map[string][]string{}}
	if projectDir != "" {
		if abs, err := filepath.Abs(projectDir); err == nil {
			m.root = strings.TrimSuffix(filepath.ToSlash(abs), "/") + "/"
		}
	}
	for _, e := range entries {
		if e.Class != "" {
			m.classes[e.Class] = e
		} else {
			m.globals = append(m.globals, e)
		}
	}
	return m
}

// location returns "path:line" and a readable name for an entry: the
// identifier its source line assigns, else the function that declared it.
func (m *styleMap) location(e devStyle) (source, name string) {
	if e.File == "" {
		return "", ""
	}
	file := filepath.ToSlash(e.File)
	inProject := m.root != "" && len(file) > len(m.root) &&
		(strings.HasPrefix(file, m.root) || runtime.GOOS == "windows" && strings.EqualFold(file[:len(m.root)], m.root))
	if inProject {
		// Only files of the project are read.
		name = m.nameAt(file, e.Line)
		file = file[len(m.root):]
	} else if parts := strings.Split(file, "/"); len(parts) > 2 {
		file = strings.Join(parts[len(parts)-2:], "/")
	}
	if name == "" && !strings.HasSuffix(e.Func, ".init") {
		name = e.Func
	}
	return file + ":" + strconv.Itoa(e.Line), name
}

func (m *styleMap) nameAt(file string, line int) string {
	lines, ok := m.files[file]
	if !ok {
		if data, err := os.ReadFile(filepath.FromSlash(file)); err == nil {
			lines = strings.Split(string(data), "\n")
		}
		m.files[file] = lines
	}
	if line < 1 || line > len(lines) {
		return ""
	}
	if match := declaredName.FindStringSubmatch(lines[line-1]); match != nil && match[1] != "_" {
		return match[1]
	}
	return ""
}

// located returns the entry that gives class a source: its own, or for a class
// the renderer merged, that of the first part that has one.
func (m *styleMap) located(class string, depth int) (devStyle, bool) {
	e, ok := m.classes[class]
	if !ok || depth > 8 {
		return devStyle{}, false
	}
	if e.File != "" {
		return e, true
	}
	for _, p := range e.Parts {
		if found, ok := m.located(p, depth+1); ok {
			return found, true
		}
	}
	return devStyle{}, false
}

// declEntry returns the entry that wrote prop for class: the last part that
// declares it with the value the class ended up with, else the class itself.
func (m *styleMap) declEntry(class, prop string, depth int) (devStyle, bool) {
	e, ok := m.classes[class]
	if !ok || depth > 8 {
		return devStyle{}, false
	}
	value, declared := e.Decls[prop]
	for i := len(e.Parts) - 1; i >= 0; i-- {
		if part, ok := m.classes[e.Parts[i]]; ok && declared && part.Decls[prop] == value {
			if found, ok := m.declEntry(e.Parts[i], prop, depth+1); ok {
				return found, true
			}
		}
	}
	if e.File != "" {
		return e, true
	}
	return m.located(class, depth)
}

// classesIn returns the hashed classes a selector names, with their sources.
func (m *styleMap) classesIn(selector string) []mcpserver.StyleClass {
	var out []mcpserver.StyleClass
	for _, match := range classInSelector.FindAllStringSubmatch(selector, -1) {
		class := match[1]
		if _, ok := m.classes[class]; !ok || slices.ContainsFunc(out, func(c mcpserver.StyleClass) bool { return c.Class == class }) {
			continue
		}
		c := mcpserver.StyleClass{Class: class}
		if e, ok := m.located(class, 0); ok {
			c.Source, c.Name = m.location(e)
		}
		out = append(out, c)
	}
	return out
}

// squash drops the spaces and quotes a browser adds or changes when it writes
// a selector, query or value back.
func squash(s string) string {
	return strings.NewReplacer(" ", "", `"`, "", "'", "", "\n", "").Replace(s)
}

// global returns the global rule that wrote prop in a rule of the page: same
// layer, selector and media, preferring the one with the same value.
func (m *styleMap) global(layer, selector, media, prop, value string) (devStyle, bool) {
	var found devStyle
	ok := false
	for _, g := range m.globals {
		if g.Layer != layer || squash(g.Selector) != squash(selector) || squash(g.Media) != squash(media) {
			continue
		}
		v, has := g.Decls[prop]
		if !has {
			continue
		}
		if squash(v) == squash(value) {
			return g, true
		}
		if !ok {
			found, ok = g, true
		}
	}
	return found, ok
}

// declSource returns the source and name of one declaration of a page rule.
func (m *styleMap) declSource(r *cascadeRule, d *cascadeDecl) (source, name string) {
	for _, c := range m.classesIn(r.selector) {
		if e, ok := m.declEntry(c.Class, d.name, 0); ok {
			return m.location(e)
		}
	}
	if r.origin == originAuthor {
		if g, ok := m.global(r.layer, r.selector, strings.Join(r.media, " and "), d.name, d.value); ok {
			return m.location(g)
		}
	}
	return "", ""
}
