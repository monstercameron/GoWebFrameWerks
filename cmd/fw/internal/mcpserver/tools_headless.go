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
	headlessCmdGracePeriod    = 10 * time.Second
	headlessCmdWaitDelay      = 3 * time.Second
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

	// Give go test -timeout=<N>s a grace period to dump goroutine stacks and
	// flush JSON output before exec.CommandContext cancels the subprocess.
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second+headlessCmdGracePeriod)
	defer cancel()

	cmdArgs := []string{"test", "-json", "-count=1", fmt.Sprintf("-timeout=%ds", timeoutSec)}
	if runFilter != "" {
		cmdArgs = append(cmdArgs, "-run="+runFilter)
	}
	cmdArgs = append(cmdArgs, pkgPattern)

	cmd := exec.CommandContext(runCtx, "go", cmdArgs...)
	cmd.Dir = s.effectiveProjectDir()
	cmd.WaitDelay = headlessCmdWaitDelay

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

type runningTestKey struct {
	pkg  string
	test string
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
	runningTests := make(map[runningTestKey]bool)
	var runningOrder []runningTestKey
	var nonJSONLines []string
	hasBuildFailure := false
	hasTimeoutOutput := false

	buildUnfinishedOutput := func(k runningTestKey) string {
		var parts []string
		testBody := strings.TrimSpace(strings.Join(testOutputs[k.pkg+"::"+k.test], ""))
		if testBody != "" {
			parts = append(parts, testBody)
		}
		pkgBody := strings.TrimSpace(strings.Join(testOutputs[k.pkg+"::"], ""))
		if pkgBody != "" && !strings.Contains(testBody, pkgBody) {
			parts = append(parts, pkgBody)
		}
		if len(parts) == 0 && len(nonJSONLines) > 0 {
			if nonJSON := strings.TrimSpace(strings.Join(nonJSONLines, "\n")); nonJSON != "" {
				parts = append(parts, nonJSON)
			}
		}
		if len(parts) == 0 {
			return "test started but did not finish (package crashed or exited prematurely)"
		}
		return strings.Join(parts, "\n")
	}

	emitUnfinishedForPkg := func(pkg string) int {
		emitted := 0
		for _, k := range runningOrder {
			if !runningTests[k] {
				continue
			}
			if pkg != "" && k.pkg != pkg {
				continue
			}
			delete(runningTests, k)
			res.Failed++
			pkgHadTestFail[k.pkg] = true
			body := buildUnfinishedOutput(k)
			if strings.Contains(body, "test timed out after") {
				hasTimeoutOutput = true
			}
			res.Failures = append(res.Failures, headlessFailure{
				Pkg:    k.pkg,
				Test:   k.test,
				Output: truncateHeadlessOutput(body, maxFailureOutputBytes),
			})
			emitted++
		}
		return emitted
	}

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
		case "run":
			if ev.Test != "" {
				k := runningTestKey{pkg: ev.Package, test: ev.Test}
				if !runningTests[k] {
					runningTests[k] = true
					runningOrder = append(runningOrder, k)
				}
			}
		case "output":
			if ev.Output != "" {
				key := ev.Package + "::" + ev.Test
				testOutputs[key] = append(testOutputs[key], ev.Output)
				if strings.Contains(ev.Output, "test timed out after") {
					hasTimeoutOutput = true
				}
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
				delete(runningTests, runningTestKey{pkg: ev.Package, test: ev.Test})
				res.Passed++
			}
		case "skip":
			if ev.Test != "" {
				delete(runningTests, runningTestKey{pkg: ev.Package, test: ev.Test})
				res.Skipped++
			}
		case "fail":
			if ev.Test != "" {
				delete(runningTests, runningTestKey{pkg: ev.Package, test: ev.Test})
				res.Failed++
				pkgHadTestFail[ev.Package] = true
				body := strings.TrimSpace(strings.Join(testOutputs[ev.Package+"::"+ev.Test], ""))
				res.Failures = append(res.Failures, headlessFailure{
					Pkg:    ev.Package,
					Test:   ev.Test,
					Output: truncateHeadlessOutput(body, maxFailureOutputBytes),
				})
			} else {
				// Emit diagnostics for every unfinished running test in this failing
				// or crashed package even if another test in the package already failed.
				emitted := emitUnfinishedForPkg(ev.Package)
				if emitted == 0 && !pkgHadTestFail[ev.Package] && !pkgHadBuildFail[ev.Package] && !pkgHadBuildFail[ev.FailedBuild] {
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
	}

	if errors.Is(ctxErr, context.DeadlineExceeded) {
		res.OK = false
		var runningNames []string
		var tailSections []string
		seenPkgOutput := make(map[string]bool)
		for _, k := range runningOrder {
			if !runningTests[k] {
				continue
			}
			label := k.test
			if k.pkg != "" {
				label = k.pkg + "." + k.test
			}
			runningNames = append(runningNames, label)
			if tb := strings.TrimSpace(strings.Join(testOutputs[k.pkg+"::"+k.test], "")); tb != "" {
				tailSections = append(tailSections, fmt.Sprintf("[%s]\n%s", label, tb))
			}
			if !seenPkgOutput[k.pkg] {
				seenPkgOutput[k.pkg] = true
				if pb := strings.TrimSpace(strings.Join(testOutputs[k.pkg+"::"], "")); pb != "" {
					tailSections = append(tailSections, pb)
				}
			}
		}
		if len(tailSections) == 0 {
			if nonJSON := strings.TrimSpace(strings.Join(nonJSONLines, "\n")); nonJSON != "" {
				tailSections = append(tailSections, nonJSON)
			} else if rawTail := strings.TrimSpace(string(raw)); rawTail != "" {
				tailSections = append(tailSections, rawTail)
			}
		}

		header := "headless test verification timed out"
		if len(runningNames) > 0 {
			header += "\nrunning tests: " + strings.Join(runningNames, ", ")
			res.Failed += len(runningNames)
		} else if res.Failed == 0 {
			res.Failed = 1
		}

		outMsg := header
		if tail := strings.TrimSpace(strings.Join(tailSections, "\n")); tail != "" {
			budget := maxFailureOutputBytes - len(header) - 1
			if budget > 32 {
				outMsg = header + "\n" + truncateHeadlessOutput(tail, budget)
			}
		}
		res.Failures = append(res.Failures, headlessFailure{
			Pkg:    pkgPattern,
			Test:   strings.Join(runningNames, ", "),
			Output: outMsg,
		})
		res.Hint = "Test execution timed out. Increase timeoutSec (up to 120) or narrow pkg/run to isolate slow or deadlocked tests."
		return res
	}

	if cmdErr != nil || res.Failed > 0 {
		res.OK = false
		if cmdErr != nil {
			// Flush any unfinished tests that never received a terminal event even
			// if the test binary exited before emitting a package-level fail event.
			emitUnfinishedForPkg("")
		}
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
		} else if hasTimeoutOutput {
			res.Hint = "Test execution timed out. Increase timeoutSec (up to 120) or narrow pkg/run to isolate slow or deadlocked tests."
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
