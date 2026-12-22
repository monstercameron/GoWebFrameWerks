package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wireadapter"
)

type wireCheckResult struct {
	tools.CheckResult
	Wire json.RawMessage `json:"wire,omitempty"`
}

type wireEmitter func(int, any, []diag.Diagnostic, []string) int

var errWireMissing = errors.New("missing Wire adapter")

func runWireCommand(ctx context.Context, name string, args []string, jsonOut bool, configPath string, stdout, stderr io.Writer, emit wireEmitter) int {
	usage := func(message string) int {
		return emit(exitUsageOrConfig, nil, []diag.Diagnostic{{Code: "FW-CLI-USAGE", Severity: "error", Message: message}}, nil)
	}
	if configPath != "" {
		return usage("Wire commands do not accept --config")
	}
	var data json.RawMessage
	var err error
	switch name {
	case "serve":
		path, executable, ok := wirePair(args, "--wire", "--app")
		if !ok || !filepath.IsAbs(executable) || jsonOut {
			return usage("usage: fw serve --wire <file> --app <absolute executable>")
		}
		// Pass the very same bytes to the application. Reopening the file
		// after validation would let a concurrent edit bypass the check.
		document, _, err := inspectWire(ctx, path)
		if err != nil {
			return wireFailure(ctx, err, emit)
		}
		if err := serveWireApp(ctx, executable, document, stdout, stderr); err != nil {
			return wireFailure(ctx, err, emit)
		}
		return exitOK
	case "status":
		url, app, ok := wirePair(args, "--url", "--app")
		if !ok {
			return usage("usage: fw status --url <https-url> --app <application-id>")
		}
		// Only the operator supplies the destination for the bearer token.
		request, marshalErr := json.Marshal(map[string]string{"url": url, "applicationID": app})
		if marshalErr != nil {
			return wireFailure(ctx, marshalErr, emit)
		}
		data, err = callWire(ctx, "status", request)
	case "migrate":
		if len(args) != 2 || (args[0] != "plan" && args[0] != "apply") || args[1] == "" || strings.HasPrefix(args[1], "-") {
			return usage("usage: fw migrate plan|apply <file>")
		}
		document, readErr := readWireDocument(args[1])
		if readErr != nil {
			return wireFailure(ctx, readErr, emit)
		}
		data, err = callWire(ctx, "migrate-"+args[0], document)
	default:
		return usage("unknown Wire command")
	}
	if err != nil {
		return wireFailure(ctx, err, emit)
	}
	if !jsonOut {
		if _, err := fmt.Fprintln(stdout, string(data)); err != nil {
			return exitFailure
		}
	}
	return emit(exitOK, data, nil, nil)
}

// wirePair requires both named values once and never echoes rejected arguments.
func wirePair(args []string, first, second string) (string, string, bool) {
	var a, b string
	for i := 0; i < len(args); i++ {
		key, value, inline := strings.Cut(args[i], "=")
		if !inline {
			i++
			if i == len(args) {
				return "", "", false
			}
			value = args[i]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return "", "", false
		}
		switch {
		case key == first && a == "":
			a = value
		case key == second && b == "":
			b = value
		default:
			return "", "", false
		}
	}
	return a, b, a != "" && b != ""
}

func inspectWire(ctx context.Context, path string) ([]byte, json.RawMessage, error) {
	document, err := readWireDocument(path)
	if err != nil {
		return nil, nil, err
	}
	report, err := callWire(ctx, "check", document)
	if err == nil {
		err = checkWireDeployment(document, report)
	}
	return document, report, err
}

var (
	errWireMixed  = errors.New("wire document mixes gateway and in-app settings")
	errWireDevMCP = errors.New("wire document targets the development MCP endpoint")
)

// checkWireDeployment rejects what fw-wire v1 check accepts but cannot honor. A
// gateway process ignores the in-app settings drainDelay and secrets, so one
// document carrying both leaves settings silently unused. A production document
// must not route to the MCP endpoint that only fw dev serves. The mode comes
// from the adapter's report, so the document format stays Wire's.
func checkWireDeployment(document []byte, report json.RawMessage) error {
	var effective struct {
		Source            string          `json:"source"`
		UnresolvedSecrets int             `json:"unresolvedSecrets"`
		Gateway           json.RawMessage `json:"gateway"`
	}
	if err := json.Unmarshal(report, &effective); err != nil {
		return wireadapter.ErrUnavailable
	}
	if len(effective.Gateway) > 0 && string(effective.Gateway) != "null" &&
		(effective.Source == "json" || effective.UnresolvedSecrets > 0) {
		return errWireMixed
	}
	var decoded any
	if err := json.Unmarshal(document, &decoded); err == nil && mentionsDevMCP(decoded) {
		return errWireDevMCP
	}
	return nil
}

func mentionsDevMCP(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, "/_fw/mcp")
	case []any:
		return slices.ContainsFunc(v, mentionsDevMCP)
	case map[string]any:
		for _, item := range v {
			if mentionsDevMCP(item) {
				return true
			}
		}
	}
	return false
}

func readWireDocument(path string) ([]byte, error) {
	const limit = 1 << 20
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, wireadapter.ErrInvalidRequest
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, wireadapter.ErrInvalidRequest
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, wireadapter.ErrInvalidRequest
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return nil, wireadapter.ErrInvalidRequest
	}
	return data, nil
}

func callWire(ctx context.Context, operation string, document []byte) (json.RawMessage, error) {
	executable := os.Getenv("FW_WIRE_ADAPTER")
	if !filepath.IsAbs(executable) {
		return nil, errWireMissing
	}
	return wireadapter.Run(ctx, executable, operation, document)
}

func wireFailure(ctx context.Context, err error, emit wireEmitter) int {
	code, message, id := exitFailure, "Wire operation failed", "FW-CONFIG"
	switch {
	case ctx.Err() != nil:
		code, message = exitInterrupted, "Wire operation interrupted"
	case errors.Is(err, errWireMissing):
		code, message = exitMissingDep, "set FW_WIRE_ADAPTER to the absolute path of a trusted fw-wire executable"
	case errors.Is(err, wireadapter.ErrInvalidRequest):
		code, message = exitUsageOrConfig, "invalid Wire document, endpoint or credential configuration"
	case errors.Is(err, errWireMixed):
		code, id, message = exitUsageOrConfig, "FW-CHECK-DEPLOY", "Wire document mixes gateway settings with the in-app settings drainDelay or secrets; give each deployment mode its own document"
	case errors.Is(err, errWireDevMCP):
		code, id, message = exitUsageOrConfig, "FW-CHECK-DEPLOY", "Wire document refers to the development MCP endpoint /_fw/mcp, which no production target may route to"
	}
	return emit(code, nil, []diag.Diagnostic{{Code: id, Severity: "error", Message: message}}, nil)
}
