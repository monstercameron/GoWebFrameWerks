package telemetry

import (
	"regexp"
	"strings"
)

// codeRE matches a canonical framework code such as FW-RPC-FORBIDDEN.
var codeRE = regexp.MustCompile(`\bFW-[A-Z0-9]+(?:-[A-Z0-9]+)+\b`)

// FindCode returns the first FW-* code in s, or "".
func FindCode(s string) string { return codeRE.FindString(s) }

// goTextPrefixes begin the lines the Go runtime and its logger print.
var goTextPrefixes = []string{"panic:", "fatal error:", "runtime error:", "goroutine ", "[signal ", "exit status "}

// goLogRE matches an slog text line or a fwlog JSON line.
var goLogRE = regexp.MustCompile(`^(?:time=\S+ level=|\{"time":)`)

// Classify decides the source of a console-like message.
//
// cdpSource is the browser's own source for a Log.entryAdded message ("security",
// "network", "javascript" and so on) and empty for console API calls, errors and
// issues. Go's wasm runtime writes its output through the console from
// wasm_exec.js, so a stack that passes through that file is Go output; the text
// rules cover output whose stack was not captured.
func Classify(kind, cdpSource, text string, stack []Frame) string {
	switch {
	case cdpSource == "security" || strings.Contains(text, "Content Security Policy"):
		return SourceCSP
	case cdpSource == "network":
		return SourceNetwork
	case hasPrefixAny(strings.TrimSpace(text), goTextPrefixes):
		return SourceGo
	case FindCode(text) != "":
		return SourceFramework
	}
	if kind == KindException || kind == KindRejection {
		for _, f := range stack {
			if strings.HasSuffix(f.URL, ".wasm") {
				return SourceGo
			}
		}
		return SourceJS
	}
	for _, f := range stack {
		if strings.Contains(f.URL, "wasm_exec") {
			return SourceGo
		}
	}
	trimmed := strings.TrimSpace(text)
	if goLogRE.MatchString(trimmed) {
		return SourceGo
	}
	return SourceJS
}

func hasPrefixAny(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// IsFailureText reports whether text is the Go runtime or the framework
// announcing a failure through the console: the first line of a panic or fatal
// error (Go writes them to stderr, which wasm_exec.js sends through
// console.log) or the framework's "unhandled error" line for a panic it
// recovered in an event handler or effect. Their console level says "log", so
// the level alone would hide how serious they are.
func IsFailureText(text string) bool {
	t := strings.TrimSpace(text)
	if strings.HasPrefix(t, "panic:") || strings.HasPrefix(t, "fatal error:") {
		return true
	}
	return strings.HasPrefix(t, "[fw] unhandled error") || strings.Contains(FindCode(t), "-PANIC")
}
