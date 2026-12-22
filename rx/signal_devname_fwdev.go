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
// as h.SrcLoc does, so it carries no machine path.
func (s *Signal[T]) registerAutoName(skip int) {
	_, file, line, ok := runtime.Caller(skip)
	if !ok || file == "" || line <= 0 {
		return
	}
	key := autoSignalKey(file, line)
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
