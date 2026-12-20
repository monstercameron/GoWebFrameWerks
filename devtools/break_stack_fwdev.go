//go:build fwdev

package devtools

import (
	"runtime"
	"strconv"
	"strings"
)

// devtoolsFramePrefix names this package's own functions. Only Break and captureStack
// are dropped from the top of a captured stack, so the caller of Break is the first
// frame even when the caller is in this package (its tests, for one).
const devtoolsFramePrefix = "github.com/monstercameron/GoWebFrameWerks/devtools."

func isOwnFrame(function string) bool {
	return function == devtoolsFramePrefix+"Break" || function == devtoolsFramePrefix+"captureStack"
}

// captureStack returns up to limit frames of the calling goroutine, innermost first,
// with this package's own leading frames removed. runtime.CallersFrames symbolicates
// from the build's function tables, so it works under js/wasm without DWARF.
func captureStack(limit int) []StackFrame {
	pcs := make([]uintptr, limit+8)
	n := runtime.Callers(2, pcs)
	if n == 0 {
		return nil
	}
	frames := runtime.CallersFrames(pcs[:n])
	out := make([]StackFrame, 0, limit)
	leading := true
	for {
		f, more := frames.Next()
		if f.Function != "" && !(leading && isOwnFrame(f.Function)) {
			leading = false
			out = append(out, StackFrame{Function: f.Function, File: f.File, Line: f.Line})
			if len(out) == limit {
				break
			}
		}
		if !more {
			break
		}
	}
	return out
}

// Stacks dumps every goroutine with runtime.Stack: the raw text (cut at
// MaxStackTextBytes) and the same stacks parsed into frames, at most
// MaxStackGoroutines goroutines of MaxStackFrames frames each. It answers what a hung
// page is waiting on.
func Stacks() StackDump {
	buf := make([]byte, 64<<10)
	truncated := false
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		if len(buf) >= 4<<20 {
			truncated = true
			buf = buf[:n]
			break
		}
		buf = make([]byte, len(buf)*2)
	}
	text := string(buf)
	dump := StackDump{Goroutines: parseGoroutines(text), Truncated: truncated}
	if len(text) > MaxStackTextBytes {
		cut := strings.LastIndexByte(text[:MaxStackTextBytes], '\n')
		if cut < 0 {
			cut = MaxStackTextBytes
		}
		text = text[:cut]
		dump.Truncated = true
	}
	dump.Text = text
	return dump
}

// parseGoroutines splits runtime.Stack text into goroutines and frames. A "created by"
// line and the file line under it describe the goroutine's parent and are skipped.
func parseGoroutines(text string) []GoroutineStack {
	var out []GoroutineStack
	var cur *GoroutineStack
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		switch {
		case line == "":
			cur = nil
		case strings.HasPrefix(line, "goroutine "):
			if len(out) >= MaxStackGoroutines {
				return out
			}
			out = append(out, parseGoroutineHeader(line))
			cur = &out[len(out)-1]
		case cur == nil:
		case strings.HasPrefix(line, "created by "):
			i++ // the file:line under it
		case line[0] == '\t':
		default:
			frame := StackFrame{Function: stripArgs(line)}
			if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
				i++
				frame.File, frame.Line = parseFileLine(lines[i])
			}
			if len(cur.Frames) < MaxStackFrames {
				cur.Frames = append(cur.Frames, frame)
			}
		}
	}
	return out
}

// parseGoroutineHeader reads "goroutine 7 [chan receive, 2 minutes]:".
func parseGoroutineHeader(line string) GoroutineStack {
	g := GoroutineStack{}
	rest := strings.TrimPrefix(line, "goroutine ")
	if sp := strings.IndexByte(rest, ' '); sp > 0 {
		g.ID, _ = strconv.Atoi(rest[:sp])
		rest = rest[sp+1:]
	}
	if open := strings.IndexByte(rest, '['); open >= 0 {
		if end := strings.LastIndexByte(rest, ']'); end > open {
			g.State = rest[open+1 : end]
		}
	}
	return g
}

// stripArgs removes the trailing "(0x1, 0x2)" argument list from a frame line.
func stripArgs(line string) string {
	if i := strings.LastIndexByte(line, '('); i > 0 && strings.HasSuffix(line, ")") {
		return line[:i]
	}
	return line
}

// parseFileLine reads "\t/path/file.go:12 +0x1d" into the path and line number.
func parseFileLine(line string) (string, int) {
	line = strings.TrimSpace(line)
	if i := strings.Index(line, " +0x"); i >= 0 {
		line = line[:i]
	}
	colon := strings.LastIndexByte(line, ':')
	if colon < 0 {
		return line, 0
	}
	n, err := strconv.Atoi(line[colon+1:])
	if err != nil {
		return line, 0
	}
	return line[:colon], n
}
