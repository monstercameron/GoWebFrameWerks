//go:build fwdev

package rx

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// registerAutoName names s from its creation site, "file.go:line", so the dev
// tools list it without a DevKey. skip is the runtime.Caller depth of the user
// frame: 2 when called from a constructor that calls this directly. A later
// DevKey replaces the automatic name. The name keeps the last two path elements,
// as h.SrcLoc does, so it carries no machine path. A second call on one line is
// "file.go:line#2", in evaluation order.
func (s *Signal[T]) registerAutoName(skip int) {
	// runtime.Callers counts itself and this function before the user frame.
	var pcs [2]uintptr
	n := runtime.Callers(skip+1, pcs[:])
	if n == 0 {
		return
	}
	frames := runtime.CallersFrames(pcs[:n])
	site, more := frames.Next()
	if site.File == "" || site.Line <= 0 {
		return
	}
	parent := ""
	if more {
		p, _ := frames.Next()
		parent = p.Function + ":" + strconv.Itoa(p.Line)
	}
	// Instantiations of a generic function are separate code with one caller
	// name, so the containing function tells them from two calls on a line.
	parent += "@" + strconv.FormatUint(uint64(site.Entry), 16)
	key := devhook.SiteName(site.PC, autoSignalKey(site.File, site.Line), parent)
	s.devKey = key
	devhook.RegisterAutoSignal(
		key,
		func() any { return s.Peek() },
		func(v any) bool {
			tv, ok := v.(T)
			if !ok {
				return false
			}
			s.Set(tv)
			return true
		},
		"",
	)
}

// autoSignalKey formats a creation site as "dir/file.go:line".
func autoSignalKey(file string, line int) string {
	norm := strings.ReplaceAll(file, "\\", "/")
	if last := strings.LastIndexByte(norm, '/'); last >= 0 {
		if prev := strings.LastIndexByte(norm[:last], '/'); prev >= 0 {
			norm = norm[prev+1:]
		}
	}
	return norm + ":" + strconv.Itoa(line)
}
