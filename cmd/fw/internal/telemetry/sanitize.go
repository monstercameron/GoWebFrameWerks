package telemetry

import (
	"net/url"
	"strings"
)

// Bounds on one entry, so a noisy or hostile page cannot grow the rings.
const (
	maxFrames    = 50
	maxTextBytes = 4096
	maxURLBytes  = 2048
)

// SanitizeConsole scrubs and bounds entries reported by the page. The dev
// client is script running in the page, so what it returns is not trusted:
// the same redaction as the protocol capture runs here, and fields that name
// a source or level are checked against the known values.
func SanitizeConsole(res *ConsoleResult) {
	for i := range res.Entries {
		e := &res.Entries[i]
		e.Text = Truncate(RedactText(e.Text), maxTextBytes)
		e.URL = RedactURL(e.URL)
		e.Level = NormalizeLevel(e.Level)
		switch e.Source {
		case SourceGo, SourceFramework, SourceJS, SourceCSP, SourceAudit, SourceNetwork:
		default:
			e.Source = SourceJS
		}
		switch e.Kind {
		case KindConsole, KindException, KindRejection, KindLog, KindIssue:
		default:
			e.Kind = KindConsole
		}
		e.Code = FindCode(e.Text)
		if len(e.Stack) > maxFrames {
			e.Stack = e.Stack[:maxFrames]
		}
		for j := range e.Stack {
			e.Stack[j].URL = RedactURL(e.Stack[j].URL)
		}
	}
}

// SanitizeNetwork scrubs and bounds entries reported by the page, and derives
// the fields the dev server decodes itself (path, RPC name, error code).
func SanitizeNetwork(res *NetworkResult) {
	for i := range res.Entries {
		e := &res.Entries[i]
		if u, err := url.Parse(e.URL); err == nil {
			e.Path = u.Path
		}
		e.URL = RedactURL(e.URL)
		e.RPC = RPCName(e.Path)
		e.RequestHeaders = RedactHeaders(e.RequestHeaders)
		e.ResponseHeaders = RedactHeaders(e.ResponseHeaders)
		// Only the protocol capture sees frames; a page cannot add them.
		e.Frames, e.FramesDropped = nil, 0
		e.RequestBody = RedactBody(e.RequestBody)
		e.ResponseBody = RedactBody(e.ResponseBody)
		e.ErrorText = Truncate(RedactText(e.ErrorText), 300)
		if code := bodyCode(e.ResponseBody); code != "" {
			e.Code = code
		} else if len(e.Code) > 80 || IsSensitiveName(e.Code) || strings.ContainsAny(e.Code, " \t\n") {
			e.Code = ""
		}
		if c := headerCode(e.ResponseHeaders); c != "" && e.Code == "" {
			e.Code = c
		}
	}
}
