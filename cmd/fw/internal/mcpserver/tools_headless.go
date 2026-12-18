package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	defaultHeadlessPkg        = "./..."
	defaultHeadlessTimeoutSec = 60
	minHeadlessTimeoutSec     = 5
	maxHeadlessTimeoutSec     = 120
	maxHeadlessRunFilterLen   = 256
	maxFailureOutputBytes     = 4096
)

type headlessFailure struct {
	Pkg    string `json:"pkg"`
	Test   string `json:"test"`
	Output string `json:"output"`
}

type headlessVerifyResult struct {
	OK         bool              `json:"ok"`
	Passed     int               `json:"passed"`
	Failed     int               `json:"failed"`
	Skipped    int               `json:"skipped"`
	DurationMs int64             `json:"durationMs"`
	Failures   []headlessFailure `json:"failures"`
	Hint       string            `json:"hint"`
}

type goTestJSONEvent struct {
	Action      string  `json:"Action"`
	Package     string  `json:"Package"`
	ImportPath  string  `json:"ImportPath"`
	Test        string  `json:"Test"`
	Elapsed     float64 `json:"Elapsed"`
	Output      string  `json:"Output"`
	FailedBuild string  `json:"FailedBuild"`
}

func (s *Server) registerHeadlessTools() {
	s.registerTool(toolDef{
		Name:        "fw_verify_headless",
		Description: "Run headless Go testkit/sim verification tests (go test -json -count=1) and return structured pass/fail diagnostics for closed-loop agent iteration",
		InputSchema: objSchema(map[string]any{
			"pkg":        strProp("Project-relative Go package pattern to verify (default ./...)"),
			"run":        strProp("Optional -run regular expression filter for test names"),
			"timeoutSec": intProp("Execution timeout in seconds (clamped to 5..120, default 60)"),
		}),
		Handler: s.handleVerifyHeadless,
	})
}

func (s *Server) handleVerifyHeadless(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
	rawPkg, _ := args["pkg"].(string)
	pkgPattern, err := s.validateHeadlessPkg(rawPkg)
	if err != nil {
		return toolErr(
			"FW-MCP-HEADLESS-INVALID-PKG",
			err.Error(),
			"Use a project-relative Go package pattern such as \".\", \"./...\", or \"./app/...\".",
			false,
			nil,
		), nil
	}

	rawRun, _ := args["run"].(string)
	runFilter, err := validateHeadlessRunFilter(rawRun)
	if err != nil {
		return toolErr(
			"FW-MCP-HEADLESS-INVALID-RUN",
			err.Error(),
			"Provide a valid Go regular expression without leading '-' or control characters.",
			false,
			nil,
		), nil
	}

	timeoutSec := clampHeadlessTimeout(args)

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmdArgs := []string{"test", "-json", "-count=1", fmt.Sprintf("-timeout=%ds", timeoutSec)}
	if runFilter != "" {
		cmdArgs = append(cmdArgs, "-run="+runFilter)
	}
	cmdArgs = append(cmdArgs, pkgPattern)

	cmd := exec.CommandContext(runCtx, "go", cmdArgs...)
	cmd.Dir = s.effectiveProjectDir()

	start := time.Now()
	out, cmdErr := cmd.CombinedOutput()
	durationMs := time.Since(start).Milliseconds()

	res := parseHeadlessTestOutput(out, pkgPattern, durationMs, cmdErr, runCtx.Err())
	return toolOK("", res), nil
}

func clampHeadlessTimeout(args map[string]any) int {
	if _, provided := args["timeoutSec"]; !provided {
		return defaultHeadlessTimeoutSec
	}
	t := intArg(args, "timeoutSec", defaultHeadlessTimeoutSec)
	if t < minHeadlessTimeoutSec {
		return minHeadlessTimeoutSec
	}
	if t > maxHeadlessTimeoutSec {
		return maxHeadlessTimeoutSec
	}
	return t
}

func (s *Server) validateHeadlessPkg(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultHeadlessPkg, nil
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("invalid pkg %q: package pattern cannot start with '-'", raw)
	}
	if strings.ContainsAny(trimmed, " \t\r\n\\:") || containsControlChar(trimmed) {
		return "", fmt.Errorf("invalid pkg %q: contains forbidden characters", raw)
	}
	if trimmed != "." && !strings.HasPrefix(trimmed, "./") {
		return "", fmt.Errorf("invalid pkg %q: must be '.' or a project-relative pattern starting with './'", raw)
	}
	if trimmed == "." || trimmed == "./..." {
		return trimmed, nil
	}

	parts := strings.Split(trimmed, "/")
	baseSegments := make([]string, 0, len(parts))
	seenWildcard := false
	for i, seg := range parts {
		if i == 0 {
			// Guaranteed "." from prefix check.
			continue
		}
		if seg == "" {
			return "", fmt.Errorf("invalid pkg %q: empty path segment", raw)
		}
		if seg == ".." {
			return "", fmt.Errorf("invalid pkg %q: path traversal '..' is forbidden", raw)
		}
		if seg == "..." {
			seenWildcard = true
			continue
		}
		if strings.Contains(seg, "..") {
			return "", fmt.Errorf("invalid pkg %q: invalid segment %q", raw, seg)
		}
		for j := 0; j < len(seg); j++ {
			c := seg[j]
			ok := (c >= 'a' && c <= 'z') ||
				(c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') ||
				c == '.' || c == '_' || c == '-'
			if !ok {
				return "", fmt.Errorf("invalid pkg %q: forbidden character %q in segment %q", raw, c, seg)
			}
		}
		if !seenWildcard {
			baseSegments = append(baseSegments, seg)
		}
	}

	baseRel := "."
	if len(baseSegments) > 0 {
		baseRel = "./" + strings.Join(baseSegments, "/")
	}
	if _, _, err := s.resolveProjectPath(baseRel); err != nil {
		return "", fmt.Errorf("invalid pkg %q: %w", raw, err)
	}
	return trimmed, nil
}

func validateHeadlessRunFilter(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	if len(raw) > maxHeadlessRunFilterLen {
		return "", fmt.Errorf("run filter exceeds maximum length of %d characters", maxHeadlessRunFilterLen)
	}
	if strings.HasPrefix(raw, "-") {
		return "", fmt.Errorf("invalid run filter %q: cannot start with '-'", raw)
	}
	if containsControlChar(raw) {
		return "", fmt.Errorf("invalid run filter %q: contains forbidden control characters", raw)
	}
	if _, err := regexp.Compile(raw); err != nil {
		return "", fmt.Errorf("invalid run regex %q: %w", raw, err)
	}
	return raw, nil
}

func containsControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func parseHeadlessTestOutput(raw []byte, pkgPattern string, durationMs int64, cmdErr, ctxErr error) headlessVerifyResult {
	res := headlessVerifyResult{
		DurationMs: durationMs,
		Failures:   []headlessFailure{},
	}

	testOutputs := make(map[string][]string)
	buildOutputs := make(map[string][]string)
	pkgHadTestFail := make(map[string]bool)
	pkgHadBuildFail := make(map[string]bool)
	var nonJSONLines []string
	hasBuildFailure := false

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev goTestJSONEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Action == "" {
			nonJSONLines = append(nonJSONLines, line)
			continue
		}

		switch ev.Action {
		case "output":
			if ev.Output != "" {
				key := ev.Package + "::" + ev.Test
				testOutputs[key] = append(testOutputs[key], ev.Output)
			}
		case "build-output":
			if ev.Output != "" {
				buildOutputs[ev.ImportPath] = append(buildOutputs[ev.ImportPath], ev.Output)
			}
		case "build-fail":
			hasBuildFailure = true
			pkgHadBuildFail[ev.ImportPath] = true
			res.Failed++
			body := strings.TrimSpace(strings.Join(buildOutputs[ev.ImportPath], ""))
			if body == "" {
				body = "build failed"
			}
			res.Failures = append(res.Failures, headlessFailure{
				Pkg:    ev.ImportPath,
				Test:   "",
				Output: truncateHeadlessOutput(body, maxFailureOutputBytes),
			})
		case "pass":
			if ev.Test != "" {
				res.Passed++
			}
		case "skip":
			if ev.Test != "" {
				res.Skipped++
			}
		case "fail":
			if ev.Test != "" {
				res.Failed++
				pkgHadTestFail[ev.Package] = true
				body := strings.TrimSpace(strings.Join(testOutputs[ev.Package+"::"+ev.Test], ""))
				res.Failures = append(res.Failures, headlessFailure{
					Pkg:    ev.Package,
					Test:   ev.Test,
					Output: truncateHeadlessOutput(body, maxFailureOutputBytes),
				})
			} else if !pkgHadTestFail[ev.Package] && !pkgHadBuildFail[ev.Package] && !pkgHadBuildFail[ev.FailedBuild] {
				res.Failed++
				body := strings.TrimSpace(strings.Join(testOutputs[ev.Package+"::"], ""))
				if body == "" && ev.FailedBuild != "" {
					body = strings.TrimSpace(strings.Join(buildOutputs[ev.FailedBuild], ""))
					hasBuildFailure = true
				}
				if body == "" {
					body = "package failed"
				}
				res.Failures = append(res.Failures, headlessFailure{
					Pkg:    ev.Package,
					Test:   "",
					Output: truncateHeadlessOutput(body, maxFailureOutputBytes),
				})
			}
		}
	}

	if errors.Is(ctxErr, context.DeadlineExceeded) {
		res.OK = false
		if res.Failed == 0 {
			res.Failed = 1
		}
		res.Failures = append(res.Failures, headlessFailure{
			Pkg:    pkgPattern,
			Test:   "",
			Output: "headless test verification timed out",
		})
		res.Hint = "Test execution timed out. Increase timeoutSec (up to 120) or narrow pkg/run to isolate slow or deadlocked tests."
		return res
	}

	if cmdErr != nil || res.Failed > 0 {
		res.OK = false
		if len(res.Failures) == 0 {
			res.Failed++
			fallback := strings.TrimSpace(strings.Join(nonJSONLines, "\n"))
			if fallback == "" {
				fallback = strings.TrimSpace(string(raw))
			}
			if fallback == "" {
				fallback = cmdErr.Error()
			}
			res.Failures = append(res.Failures, headlessFailure{
				Pkg:    pkgPattern,
				Test:   "",
				Output: truncateHeadlessOutput(fallback, maxFailureOutputBytes),
			})
		}
		if hasBuildFailure {
			res.Hint = "Fix the Go compilation error(s) in failures and re-run fw_verify_headless to verify."
		} else {
			res.Hint = "Inspect the failing test output above, fix the issue, and re-run fw_verify_headless with pkg and run to confirm."
		}
		return res
	}

	res.OK = true
	if res.Passed == 0 && res.Skipped == 0 {
		res.Hint = "No tests executed for the selected pkg/run filter; verify test file naming and filter regex."
	} else {
		res.Hint = "All headless verification tests passed."
	}
	return res
}

func truncateHeadlessOutput(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes || maxBytes <= 32 {
		return s
	}
	const prefix = "...[truncated]\n"
	keep := maxBytes - len(prefix)
	return prefix + s[len(s)-keep:]
}
