package main

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// browserUsage is the usage line of `fw browser`.
const browserUsage = "usage: fw browser open [--url <path>] [--viewport <W>x<H>] [--locale <tag>] [--color-scheme light|dark] [--reduced-motion] [--timeout <duration>] | fw browser close <sessionId> | fw browser list"

// browserArgs is the parsed form of a `fw browser` command line.
type browserArgs struct {
	action    string
	open      mcpserver.BrowserOpenRequest
	sessionID string
}

// parseBrowserArgs parses `fw browser open|close|list`. It returns a usage
// message when the action or a flag is unknown or missing a value.
func parseBrowserArgs(args []string) (browserArgs, string) {
	if len(args) == 0 {
		return browserArgs{}, browserUsage
	}
	out := browserArgs{action: args[0]}
	rest := args[1:]
	switch out.action {
	case "list":
		if len(rest) != 0 {
			return browserArgs{}, browserUsage
		}
	case "close":
		if len(rest) != 1 || rest[0] == "" || strings.HasPrefix(rest[0], "--") {
			return browserArgs{}, browserUsage
		}
		out.sessionID = rest[0]
	case "open":
		if msg := parseBrowserOpenFlags(rest, &out.open); msg != "" {
			return browserArgs{}, msg
		}
	default:
		return browserArgs{}, fmt.Sprintf("unknown fw browser action %q; %s", out.action, browserUsage)
	}
	return out, ""
}

// parseBrowserOpenFlags fills req from the flags of `fw browser open`.
func parseBrowserOpenFlags(args []string, req *mcpserver.BrowserOpenRequest) string {
	value := func(i *int, name string) (string, bool) {
		a := args[*i]
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			return v, v != ""
		}
		if *i+1 >= len(args) || args[*i+1] == "" || strings.HasPrefix(args[*i+1], "--") {
			return "", false
		}
		*i++
		return args[*i], true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name := a
		if k := strings.IndexByte(a, '='); k > 0 {
			name = a[:k]
		}
		switch name {
		case "--reduced-motion":
			req.ReducedMotion = true
		case "--url", "--locale", "--color-scheme", "--viewport", "--timeout":
			v, ok := value(&i, name)
			if !ok {
				return "missing value for " + name + " in fw browser open"
			}
			switch name {
			case "--url":
				req.URL = v
			case "--locale":
				req.Locale = v
			case "--color-scheme":
				if v != "light" && v != "dark" {
					return fmt.Sprintf("invalid --color-scheme %q for fw browser open (expected light or dark)", v)
				}
				req.ColorScheme = v
			case "--viewport":
				w, h, ok := strings.Cut(v, "x")
				width, werr := strconv.Atoi(w)
				height, herr := strconv.Atoi(h)
				if !ok || werr != nil || herr != nil || width <= 0 || height <= 0 {
					return fmt.Sprintf("invalid --viewport %q for fw browser open (expected <W>x<H>, for example 390x844)", v)
				}
				req.Viewport = &mcpserver.BrowserViewport{Width: width, Height: height}
			case "--timeout":
				d, err := time.ParseDuration(v)
				if err != nil || d <= 0 {
					return fmt.Sprintf("invalid --timeout %q for fw browser open (expected Go duration, e.g. 30s)", v)
				}
				req.TimeoutMs = int(d / time.Millisecond)
			}
		default:
			return browserUsage
		}
	}
	return ""
}

// browserResult is the JSON data of a `fw browser` command.
type browserResult struct {
	Browser  *mcpserver.BrowserInfo  `json:"browser,omitempty"`
	Browsers []mcpserver.BrowserInfo `json:"browsers,omitempty"`
	Closed   string                  `json:"closed,omitempty"`
}

// runBrowserCommand asks the running dev server (found through .fw/dev.json)
// to open, close or list its managed headless browsers.
func runBrowserCommand(ctx context.Context, wd string, args []string, jsonOut bool, stderr io.Writer, emit func(int, any, []diag.Diagnostic, []string) int) int {
	parsed, errMsg := parseBrowserArgs(args)
	if errMsg != "" {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: errMsg}}, nil)
	}
	fail := func(err error) int {
		code := "FW-BROWSER"
		if c, ok := err.(interface{ FWCode() string }); ok && c.FWCode() != "" {
			code = c.FWCode()
		}
		return emit(exitFailure, nil, []diag.Diagnostic{{Code: code, Severity: "error", Message: err.Error()}}, nil)
	}
	hub := mcpserver.NewRemoteHub(wd)
	var res browserResult
	switch parsed.action {
	case "open":
		info, err := hub.OpenBrowser(ctx, parsed.open)
		if err != nil {
			return fail(err)
		}
		res.Browser = &info
		if !jsonOut {
			fmt.Fprintf(stderr, "opened %s session=%s pid=%d url=%s\n", info.Product, info.SessionID, info.PID, info.URL)
		}
	case "close":
		if err := hub.CloseBrowser(ctx, parsed.sessionID); err != nil {
			return fail(err)
		}
		res.Closed = parsed.sessionID
		if !jsonOut {
			fmt.Fprintf(stderr, "closed %s\n", parsed.sessionID)
		}
	case "list":
		list, err := hub.ListBrowsers(ctx)
		if err != nil {
			return fail(err)
		}
		res.Browsers = list
		if !jsonOut {
			for _, b := range list {
				fmt.Fprintf(stderr, "session=%s pid=%d %s %s\n", b.SessionID, b.PID, b.Product, b.URL)
			}
			if len(list) == 0 {
				fmt.Fprintln(stderr, "no managed browsers")
			}
		}
	}
	return emit(exitOK, res, nil, nil)
}
