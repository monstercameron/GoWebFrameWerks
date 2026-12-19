// Package fwerr exposes the public GoWebFrameWerks error-code registry,
// structured Error type, cross-package code inspection helpers, and custom
// application error-code registration.
//
// It imports zero fmt and zero reflect so it remains tiny in both native and
// WebAssembly builds.
package fwerr

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Code identifies a framework (FW-*) or application-registered (PREFIX-*) error code.
type Code string

// Entry describes static catalog metadata for a framework or custom application error code.
type Entry struct {
	Code         Code
	Family       string
	Recoverable  bool
	ModeBehavior string
	Headline     string
	Fix          string
}

// Error is a structured error carrying a canonical code, remediation context,
// and optional runtime diagnostics.
type Error struct {
	Code         Code
	Detail       string
	Cause        error
	Route        string
	Component    string
	RequestID    string
	RecentCauses []string
	Stack        []byte
}

// Sentinel errors returned by Register.
var (
	ErrInvalidCode   = errors.New("fwerr: invalid error code format (expected uppercase PREFIX-NAME)")
	ErrReservedCode  = errors.New("fwerr: FW-* prefix is reserved for framework error codes")
	ErrDuplicateCode = errors.New("fwerr: error code is already registered")
	ErrEmptyHeadline = errors.New("fwerr: entry headline must not be empty")
)

var (
	regMu  sync.RWMutex
	custom map[string]Entry
)

// New constructs a structured *Error for code. When detail is empty and code
// exists in the framework or custom catalog, its Headline is used.
func New(code Code, detail string, cause error) *Error {
	if detail == "" {
		if entry, ok := Lookup(string(code)); ok {
			detail = entry.Headline
		}
	}
	return &Error{
		Code:   code,
		Detail: detail,
		Cause:  cause,
	}
}

// Error returns the code and detail as "[FW-CODE] detail", or just the code when there is no detail.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Detail == "" {
		return "[" + string(e.Code) + "]"
	}
	return "[" + string(e.Code) + "] " + e.Detail
}

// Unwrap returns the wrapped cause so errors.Is and errors.As can see it.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// FWCode returns the error code string for cross-package inspection via CodeOf and Is.
func (e *Error) FWCode() string {
	if e == nil {
		return ""
	}
	return string(e.Code)
}

type coder interface {
	FWCode() string
}

type singleUnwrapper interface {
	Unwrap() error
}

type multiUnwrapper interface {
	Unwrap() []error
}

// CodeOf extracts the first non-empty FW-* or custom application error code
// found anywhere in err's unwrap chain.
func CodeOf(err error) string {
	var found string
	walkErrorChain(err, func(code string) bool {
		found = code
		return true
	})
	return found
}

// Is reports whether any error in err's unwrap chain carries the given code.
func Is(err error, code string) bool {
	if err == nil || code == "" {
		return false
	}
	matched := false
	walkErrorChain(err, func(c string) bool {
		if c == code {
			matched = true
			return true
		}
		return false
	})
	return matched
}

func walkErrorChain(err error, visit func(code string) bool) bool {
	if err == nil {
		return false
	}
	if c, ok := err.(coder); ok {
		if code := c.FWCode(); code != "" && visit(code) {
			return true
		}
	}
	switch u := err.(type) {
	case singleUnwrapper:
		return walkErrorChain(u.Unwrap(), visit)
	case multiUnwrapper:
		for _, sub := range u.Unwrap() {
			if walkErrorChain(sub, visit) {
				return true
			}
		}
	}
	return false
}

// isValidCustomCode checks that s matches <UPPER_PREFIX>-<UPPER_NAME...> where
// prefix begins with A-Z and contains only A-Z0-9, and suffix contains only
// A-Z0-9- with no leading, trailing, or consecutive hyphens.
func isValidCustomCode(s string) bool {
	if len(s) < 3 {
		return false
	}
	dash := strings.IndexByte(s, '-')
	if dash <= 0 || dash == len(s)-1 {
		return false
	}
	prefix := s[:dash]
	suffix := s[dash+1:]
	if prefix[0] < 'A' || prefix[0] > 'Z' {
		return false
	}
	for i := 1; i < len(prefix); i++ {
		ch := prefix[i]
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	if suffix[0] == '-' || suffix[len(suffix)-1] == '-' {
		return false
	}
	prevDash := false
	for i := 0; i < len(suffix); i++ {
		ch := suffix[i]
		if ch == '-' {
			if prevDash {
				return false
			}
			prevDash = true
			continue
		}
		prevDash = false
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}

// Register registers a custom application error code (e.g. MYAPP-AUTH-DENIED).
// It validates uppercase PREFIX-NAME syntax, rejects reserved FW-* codes, and
// rejects duplicate registrations.
func Register(entry Entry) error {
	raw := string(entry.Code)
	if !isValidCustomCode(raw) {
		return ErrInvalidCode
	}
	if strings.HasPrefix(raw, "FW-") {
		return ErrReservedCode
	}
	if entry.Headline == "" {
		return ErrEmptyHeadline
	}
	if entry.Family == "" {
		dash := strings.IndexByte(raw, '-')
		entry.Family = strings.ToLower(raw[:dash])
	}
	if entry.ModeBehavior == "" {
		entry.ModeBehavior = "always-error"
	}

	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := custom[raw]; exists {
		return ErrDuplicateCode
	}
	if custom == nil {
		custom = make(map[string]Entry)
	}
	custom[raw] = entry
	return nil
}

func fromSpec(s errcode.Spec) Entry {
	return Entry{
		Code:         Code(s.Code),
		Family:       s.Family,
		Recoverable:  s.Recoverable,
		ModeBehavior: s.ModeBehavior,
		Headline:     s.Headline,
		Fix:          s.Remediation,
	}
}

// Lookup returns metadata for a built-in framework code or a registered custom code.
func Lookup(code string) (Entry, bool) {
	if spec, ok := errcode.Lookup(errcode.Code(code)); ok {
		return fromSpec(spec), true
	}
	regMu.RLock()
	entry, ok := custom[code]
	regMu.RUnlock()
	return entry, ok
}

// AllEntries returns all built-in framework and app-registered error codes,
// sorted deterministically by Code.
func AllEntries() []Entry {
	specs := errcode.All()
	regMu.RLock()
	out := make([]Entry, 0, len(specs)+len(custom))
	for _, s := range specs {
		out = append(out, fromSpec(s))
	}
	for _, e := range custom {
		out = append(out, e)
	}
	regMu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].Code < out[j].Code
	})
	return out
}

// RenderMarkdownCatalog renders the merged framework and custom error-code
// catalog as a deterministic Markdown table compatible with docs/error-codes.md.
func RenderMarkdownCatalog() string {
	entries := AllEntries()
	var b strings.Builder
	b.Grow(len(entries) * 160)
	b.WriteString("# GoWebFrameWerks Error Code Catalog\n\n")
	b.WriteString("Generated from `internal/errcode/errcode.go` and registered `fwerr` application codes.\n\n")
	b.WriteString("| Code | Family | Recoverable | Headline | Remediation | Mode Behavior |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, e := range entries {
		b.WriteString("| `")
		b.WriteString(escapeCell(string(e.Code)))
		b.WriteString("` | `")
		b.WriteString(escapeCell(e.Family))
		b.WriteString("` | ")
		b.WriteString(strconv.FormatBool(e.Recoverable))
		b.WriteString(" | ")
		b.WriteString(escapeCell(e.Headline))
		b.WriteString(" | ")
		b.WriteString(escapeCell(e.Fix))
		b.WriteString(" | `")
		b.WriteString(escapeCell(e.ModeBehavior))
		b.WriteString("` |\n")
	}
	return b.String()
}

func escapeCell(s string) string {
	if !strings.ContainsAny(s, "|\r\n") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}
