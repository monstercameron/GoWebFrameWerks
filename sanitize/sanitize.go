// Package sanitize provides zero-reflection, zero-regexp URL protocol
// sanitization, unsafe HTML attribute blocking, and allowlist HTML sanitization
// producing typed SafeHTML values for h.RawHTML.
package sanitize

// SafeHTML is a sealed string wrapper representing sanitized HTML safe to
// pass to h.RawHTML. Only sanitize.HTML or sanitize.TrustedHTML can produce it.
type SafeHTML struct {
	html string
}

// String returns the sanitized HTML string.
func (s SafeHTML) String() string { return s.html }

// TrustedHTML wraps a developer-audited HTML string as SafeHTML.
// Flagged for audit by `fw vet`.
func TrustedHTML(raw string) SafeHTML { return SafeHTML{html: raw} }
