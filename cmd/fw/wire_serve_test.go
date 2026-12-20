package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestServeWireAppForwardsInputAndFiltersEnvironment(t *testing.T) {
	setWireServeSecretEnv(t)
	stdout := &wireServeOutput{ready: make(chan struct{})}
	var stderr bytes.Buffer
	document := []byte("validated config bytes\x00\n")
	if err := serveWireApp(context.Background(), wireServeTestExecutable(t), document, stdout, &stderr); err != nil {
		t.Fatalf("serveWireApp() error = %v", err)
	}
	if got, want := stdout.String(), string(document); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got, want := stderr.String(), "status=false migration=false adapter=false\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestServeWireAppSanitizesStartAndExitErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-wire-app")
	if runtime.GOOS == "windows" {
		missing += ".exe"
	}
	if err := serveWireApp(context.Background(), missing, nil, io.Discard, io.Discard); !errors.Is(err, errWireServeUnavailable) {
		t.Fatalf("missing executable error = %v, want %v", err, errWireServeUnavailable)
	}

	var stdout, stderr bytes.Buffer
	t.Setenv("FW_WIRE_SERVE_FIXTURE", "fail")
	err := serveWireApp(context.Background(), wireServeTestExecutable(t), nil, &stdout, &stderr)
	if !errors.Is(err, errWireServeUnavailable) {
		t.Fatalf("child exit error = %v, want %v", err, errWireServeUnavailable)
	}
	if strings.Contains(err.Error(), "fixture private detail") {
		t.Fatalf("child exit error leaked internals: %v", err)
	}
}

func TestServeWireAppCancellationReturnsContextError(t *testing.T) {
	t.Setenv("FW_WIRE_SERVE_FIXTURE", "wait")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stdout := &wireServeOutput{ready: make(chan struct{})}
	executable := wireServeTestExecutable(t)
	var childErr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- serveWireApp(ctx, executable, nil, stdout, &childErr)
	}()
	select {
	case <-stdout.ready:
	case <-time.After(5 * time.Second):
		t.Fatalf("child did not become ready; stdout %q, stderr %q", stdout.String(), childErr.String())
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("serveWireApp() error = %v, want %v", err, context.Canceled)
		}
	case <-time.After(wireServeStopTimeout + 5*time.Second):
		t.Fatal("serveWireApp() did not stop the child within the bound")
	}
}

func TestServeWireAppRejectsNonAbsoluteAndNonRegularPaths(t *testing.T) {
	if err := serveWireApp(context.Background(), filepath.Base(wireServeTestExecutable(t)), nil, io.Discard, io.Discard); !errors.Is(err, errWireServeUnavailable) {
		t.Fatalf("relative executable error = %v, want %v", err, errWireServeUnavailable)
	}
	if err := serveWireApp(context.Background(), t.TempDir(), nil, io.Discard, io.Discard); !errors.Is(err, errWireServeUnavailable) {
		t.Fatalf("directory executable error = %v, want %v", err, errWireServeUnavailable)
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("FW_WIRE_SERVE_HELPER") == "1" {
		wireServeHelperProcess()
		return
	}
	os.Exit(m.Run())
}

func wireServeHelperProcess() {
	switch os.Getenv("FW_WIRE_SERVE_FIXTURE") {
	case "fail":
		_, _ = io.WriteString(os.Stderr, "fixture private detail\n")
		os.Exit(9)
	case "wait":
		_, _ = io.WriteString(os.Stdout, "ready\n")
		stopped := make(chan os.Signal, 1)
		signal.Notify(stopped, os.Interrupt)
		defer signal.Stop(stopped)
		<-stopped
		os.Exit(0)
	}

	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(10)
	}
	_, _ = os.Stdout.Write(data)
	_, _ = io.WriteString(os.Stderr, "status="+boolString(os.Getenv("WIRE_STATUS_TOKEN") != "")+
		" migration="+boolString(os.Getenv("WIRE_MIGRATION_DSN") != "")+
		" adapter="+boolString(os.Getenv("FW_WIRE_ADAPTER") != "")+"\n")
	os.Exit(0)
}

func wireServeTestExecutable(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	t.Setenv("FW_WIRE_SERVE_HELPER", "1")
	return executable
}

func setWireServeSecretEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WIRE_STATUS_TOKEN", "private-status")
	t.Setenv("WIRE_MIGRATION_DSN", "private-dsn")
	t.Setenv("FW_WIRE_ADAPTER", "private-adapter")
}

type wireServeOutput struct {
	mu    sync.Mutex
	data  bytes.Buffer
	ready chan struct{}
}

func (w *wireServeOutput) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if bytes.Contains(data, []byte("ready\n")) {
		select {
		case <-w.ready:
		default:
			close(w.ready)
		}
	}
	return w.data.Write(data)
}

func (w *wireServeOutput) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.data.String()
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
