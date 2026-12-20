package wireadapter

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// safetyTimeout only stops a broken test from hanging; no test waits it out.
const safetyTimeout = 10 * time.Second

func TestRun(t *testing.T) {
	helper := buildHelper(t)
	t.Setenv("WIRE_STATUS_TOKEN", "status-secret")
	t.Setenv("WIRE_MIGRATION_DSN", "migration-secret")

	tests := []struct {
		name      string
		operation string
		input     string
		wantData  string
		wantErr   error
	}{
		{name: "check forwards operation and input", operation: "check", input: "payload", wantData: `{"operation":"check","input":"payload","status_token":false,"migration_dsn":false}`},
		{name: "plan receives no secrets", operation: "migrate-plan", wantData: `[{"operation":"migrate-plan","input":"","status_token":false,"migration_dsn":false}]`},
		{name: "status receives only status secret", operation: "status", wantData: `{"operation":"status","input":"","status_token":true,"migration_dsn":false}`},
		{name: "apply receives only migration secret", operation: "migrate-apply", wantData: `{"operation":"migrate-apply","input":"","status_token":false,"migration_dsn":true}`},
		{name: "helper invalid request is sanitized", operation: "migrate-plan", input: "invalid", wantErr: ErrInvalidRequest},
		{name: "helper unavailable is sanitized", operation: "migrate-plan", input: "unavailable", wantErr: ErrUnavailable},
		{name: "invalid request with wrong exit fails closed", operation: "check", input: "invalid-exit1", wantErr: ErrUnavailable},
		{name: "unavailable with wrong exit fails closed", operation: "check", input: "unavailable-exit2", wantErr: ErrUnavailable},
		{name: "failure with zero exit fails closed", operation: "check", input: "invalid-exit0", wantErr: ErrUnavailable},
		{name: "success with nonzero exit fails closed", operation: "check", input: "ok-exit1", wantErr: ErrUnavailable},
		{name: "malformed response fails closed", operation: "migrate-plan", input: "malformed", wantErr: ErrUnavailable},
		{name: "extra response data fails closed", operation: "migrate-plan", input: "trailing", wantErr: ErrUnavailable},
		{name: "padded response at the cap succeeds", operation: "check", input: "padded-cap", wantData: `{}`},
		{name: "valid padded response beyond the cap fails closed", operation: "check", input: "padded-over", wantErr: ErrUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Run(context.Background(), helper, tc.operation, []byte(tc.input))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got error %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if got, want := canonicalJSON(t, got), canonicalJSON(t, []byte(tc.wantData)); got != want {
				t.Fatalf("got data %s, want %s", got, want)
			}
		})
	}
}

func TestRunDataType(t *testing.T) {
	helper := buildHelper(t)
	for _, operation := range []string{"check", "status", "migrate-plan", "migrate-apply"} {
		valid := `{}`
		if operation == "migrate-plan" {
			valid = `[]`
		}
		for _, data := range []string{`null`, `true`, `1`, `"text"`, `[]`, `{}`} {
			t.Run(operation+" "+data, func(t *testing.T) {
				var wantErr error
				if data != valid {
					wantErr = ErrUnavailable
				}
				if _, err := Run(context.Background(), helper, operation, []byte("data:"+data)); !errors.Is(err, wantErr) {
					t.Fatalf("got error %v, want %v", err, wantErr)
				}
			})
		}
	}
}

func TestParseEnvelopeRejectsNonStrictJSON(t *testing.T) {
	for _, data := range []string{
		``,
		`[]`,
		`{"version":1,"version":1,"ok":true,"data":{}}`,
		`{"ok":true,"data":{}}`,
		`{"version":1,"data":{}}`,
		`{"version":null,"ok":true,"data":{}}`,
		`{"version":2,"ok":true,"data":{}}`,
		`{"version":1,"ok":null,"data":{}}`,
		`{"version":1,"ok":"true","data":{}}`,
		`{"version":1,"ok":true}`,
		`{"version":1,"ok":true,"data":{},"error":"unavailable"}`,
		`{"version":1,"ok":false}`,
		`{"version":1,"ok":false,"data":{},"error":"unavailable"}`,
		`{"version":1,"ok":false,"error":null}`,
		`{"version":1,"ok":false,"error":"other"}`,
		`{"version":1,"ok":true,"data":{},"extra":1}`,
		`{"version":1,"ok":true,"data":{}`,
		`{"version":1,"ok":true,"data":{}} trailing`,
		"{\"version\":1,\"ok\":true,\"data\":\"\xff\"}",
	} {
		if _, err := parseEnvelope([]byte(data)); err == nil {
			t.Errorf("parseEnvelope(%q) succeeded, want error", data)
		}
	}
}

func TestRunRejectsInvalidRequests(t *testing.T) {
	helper := filepath.Join(t.TempDir(), "wire-helper")
	for _, tc := range []struct {
		name       string
		executable string
		operation  string
		input      []byte
	}{
		{name: "relative executable", executable: filepath.Base(helper), operation: "check"},
		{name: "unknown operation", executable: helper, operation: "serve"},
		{name: "oversized input", executable: helper, operation: "check", input: make([]byte, maxInputSize+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Run(context.Background(), tc.executable, tc.operation, tc.input); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("got error %v, want %v", err, ErrInvalidRequest)
			}
		})
	}
}

func TestRunMissingExecutable(t *testing.T) {
	if _, err := Run(context.Background(), filepath.Join(t.TempDir(), "missing-helper"), "check", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got error %v, want %v", err, ErrUnavailable)
	}
}

func TestOperationTimeout(t *testing.T) {
	for operation, want := range map[string]time.Duration{
		"check":         15 * time.Second,
		"status":        15 * time.Second,
		"migrate-plan":  15 * time.Second,
		"migrate-apply": 130 * time.Second,
	} {
		if got := operationTimeout(operation); got != want {
			t.Errorf("operationTimeout(%q) = %v, want %v", operation, got, want)
		}
	}
}

func TestRunDeadline(t *testing.T) {
	helper := buildHelper(t)
	listener := listen(t)
	// The helper blocks until its connection closes, so only the deadline can
	// end this call.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Run(ctx, helper, "check", []byte("block:"+listener.Addr().String())); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got error %v, want %v", err, ErrUnavailable)
	}
}

func TestRunCancelKillsHelper(t *testing.T) {
	helper := buildHelper(t)
	listener := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)
	input := []byte("block:" + listener.Addr().String())
	go func() {
		_, err := Run(ctx, helper, "check", input)
		result <- err
	}()

	conn := accept(t, listener)
	cancel()
	if err := <-result; !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got error %v, want %v", err, ErrUnavailable)
	}
	_, err := conn.Read(make([]byte, 1))
	var netErr net.Error
	if err == nil || errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatalf("got read error %v, want a connection closed by the killed helper", err)
	}
}

func TestRunWaitDelay(t *testing.T) {
	helper := buildHelper(t)
	listener := listen(t)
	// The helper succeeds but leaves a child holding its stdout open until this
	// test closes the child's connection.
	_, err := Run(context.Background(), helper, "check", []byte("linger:"+listener.Addr().String()))
	conn := accept(t, listener)
	if closeErr := conn.Close(); closeErr != nil {
		t.Errorf("Close() error = %v", closeErr)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got error %v, want %v", err, ErrUnavailable)
	}
}

func canonicalJSON(t *testing.T, data []byte) string {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("json.Unmarshal(%q) error = %v", data, err)
	}
	out, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	return string(out)
}

func listen(t *testing.T) *net.TCPListener {
	t.Helper()
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close listener: %v", err)
		}
	})
	return listener
}

func accept(t *testing.T, listener *net.TCPListener) net.Conn {
	t.Helper()
	deadline := time.Now().Add(safetyTimeout)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatalf("set accept deadline: %v", err)
	}
	conn, err := listener.Accept()
	if err != nil {
		t.Fatalf("accept helper connection: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() }) // May already be closed by the test.
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatalf("set connection deadline: %v", err)
	}
	return conn
}

func buildHelper(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	program := `package main
import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
)
const (
	success     = "{\"version\":1,\"ok\":true,\"data\":{}}"
	invalid     = "{\"version\":1,\"ok\":false,\"error\":\"invalid_request\"}"
	unavailable = "{\"version\":1,\"ok\":false,\"error\":\"unavailable\"}"
	outputCap   = 2 << 20
)
// hold blocks until the test closes the connection or kills the process.
func hold(address string) {
	conn, err := net.Dial("tcp", address)
	if err != nil { os.Exit(3) }
	io.Copy(io.Discard, conn)
}
func reply(output string, code int) {
	fmt.Print(output)
	os.Exit(code)
}
func main() {
	if len(os.Args) == 3 && os.Args[1] == "hold" { hold(os.Args[2]); return }
	if len(os.Args) != 3 || os.Args[1] != "v1" { os.Exit(2) }
	input, _ := io.ReadAll(os.Stdin)
	mode, argument, _ := strings.Cut(string(input), ":")
	switch mode {
	case "invalid": reply(invalid, 2)
	case "invalid-exit0": reply(invalid, 0)
	case "invalid-exit1": reply(invalid, 1)
	case "unavailable": reply(unavailable, 1)
	case "unavailable-exit2": reply(unavailable, 2)
	case "ok-exit1": reply(success, 1)
	case "malformed": reply("{nope", 0)
	case "trailing": reply(success+" {}", 0)
	case "padded-cap": reply(success+strings.Repeat(" ", outputCap-len(success)), 0)
	case "padded-over": reply(success+strings.Repeat(" ", outputCap-len(success)+1), 0)
	case "data": reply("{\"version\":1,\"ok\":true,\"data\":"+argument+"}", 0)
	case "block": hold(argument)
	case "linger":
		child := exec.Command(os.Args[0], "hold", argument)
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil { os.Exit(3) }
		reply(success, 0)
	default:
		data, _ := json.Marshal(map[string]any{"operation":os.Args[2], "input":string(input), "status_token":os.Getenv("WIRE_STATUS_TOKEN") != "", "migration_dsn":os.Getenv("WIRE_MIGRATION_DSN") != ""})
		if os.Args[2] == "migrate-plan" { data = []byte("["+string(data)+"]") }
		reply("{\"version\":1,\"ok\":true,\"data\":"+string(data)+"}", 0)
	}
}`
	if err := os.WriteFile(source, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(dir, "wire-helper")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", executable, source)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return executable
}
