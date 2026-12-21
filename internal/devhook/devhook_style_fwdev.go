//go:build fwdev

package devhook

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// maxTrackedStyles bounds the dev class map so an app that computes class values
// from data cannot grow it without limit; later styles go unrecorded.
const maxTrackedStyles = 16384

const modulePrefix = "github.com/monstercameron/GoWebFrameWerks/"

// stdPrefixes are the standard library packages that can sit between a css
// function and the code that called it.
var stdPrefixes = []string{"runtime.", "iter.", "slices.", "maps.", "sort.", "sync.", "strings.", "syscall/js.", "testing.", "reflect.", "internal/"}

var (
	styleMu    sync.Mutex
	styleIndex = make(map[string]int)
	styleList  []StyleMeta
)

// HasStyle reports whether class is recorded, so a repeated compile need not
// walk the stack again. A package's styles compile during init, before the
// renderer compiles anything, so the first record has the best location.
func HasStyle(class string) bool {
	styleMu.Lock()
	defer styleMu.Unlock()
	_, ok := styleIndex[class]
	return ok
}

// HasStyleParts reports whether class is recorded with the styles it is composed
// of, so a repeated merge need not list them again.
func HasStyleParts(class string) bool {
	styleMu.Lock()
	defer styleMu.Unlock()
	i, ok := styleIndex[class]
	return ok && len(styleList[i].Parts) > 0
}

// RecordStyle records m and the source location of its first caller outside the
// framework. The first location seen for a class is kept, and later records add
// only what it lacks. A record with neither a location nor parts is dropped:
// it would tell nothing, and framework-declared styles are not the app's.
func RecordStyle(m StyleMeta) {
	m.File, m.Line, m.Func = userCaller()
	if m.File == "" && len(m.Parts) == 0 && m.Class == "" {
		return
	}
	key := m.Class
	if key == "" {
		key = m.Layer + "\x00" + m.Media + "\x00" + m.Selector + "\x00" + m.File + ":" + strconv.Itoa(m.Line)
	}
	styleMu.Lock()
	defer styleMu.Unlock()
	if i, ok := styleIndex[key]; ok {
		old := &styleList[i]
		if old.File == "" {
			old.File, old.Line, old.Func = m.File, m.Line, m.Func
		}
		for _, p := range m.Parts {
			if !slices.Contains(old.Parts, p) {
				old.Parts = append(old.Parts, p)
			}
		}
		return
	}
	if len(styleList) >= maxTrackedStyles {
		return
	}
	styleIndex[key] = len(styleList)
	styleList = append(styleList, m)
}

// Styles returns the recorded styles in the order they were first compiled.
func Styles() []StyleMeta {
	styleMu.Lock()
	defer styleMu.Unlock()
	return slices.Clone(styleList)
}

// ResetStyles clears the dev class map.
func ResetStyles() {
	styleMu.Lock()
	clear(styleIndex)
	styleList = nil
	styleMu.Unlock()
}

func userCaller() (file string, line int, function string) {
	var pcs [32]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for n > 0 {
		f, more := frames.Next()
		if isUserFrame(f.Function, f.File) {
			return f.File, f.Line, shortFuncName(f.Function)
		}
		if !more {
			break
		}
	}
	return "", 0, ""
}

// isUserFrame reports whether a stack frame belongs to the application: not to
// the framework (its examples, site and tests do count) or to the standard library.
func isUserFrame(function, file string) bool {
	if function == "" || file == "" {
		return false
	}
	if strings.HasSuffix(file, "_test.go") {
		return !strings.HasPrefix(function, "testing.") && !strings.HasPrefix(function, "runtime.")
	}
	if rest, ok := strings.CutPrefix(function, modulePrefix); ok {
		return strings.HasPrefix(rest, "examples/") || strings.HasPrefix(rest, "site")
	}
	for _, p := range stdPrefixes {
		if strings.HasPrefix(function, p) {
			return false
		}
	}
	return true
}
