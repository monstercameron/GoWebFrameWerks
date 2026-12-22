package cdp

import "context"

// Reload reloads the page.
func (s *Session) Reload(ctx context.Context) error {
	return s.Call(ctx, "Page.reload", map[string]any{}, nil)
}

// AddScriptOnNewDocument runs source before any script of every later document.
func (s *Session) AddScriptOnNewDocument(ctx context.Context, source string) error {
	return s.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": source}, nil)
}
