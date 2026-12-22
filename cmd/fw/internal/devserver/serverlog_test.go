package devserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLineWriterEmitsWholeLinesAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	l := newServerLog(&out)
	w := l.writer("stdout")
	for _, chunk := range []string{"hel", "lo\nwor", "ld\r\nlast"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatalf("Write(%q) got %v", chunk, err)
		}
	}
	if got := out.String(); got != "[server] hello\n[server] world\n" {
		t.Fatalf("before Close got %q, want the two complete lines only", got)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close got %v", err)
	}
	if got := out.String(); got != "[server] hello\n[server] world\n[server] last\n" {
		t.Errorf("after Close got %q", got)
	}
	lines := l.Lines(0)
	if len(lines) != 3 || lines[2].Text != "last" || lines[0].Stream != "stdout" {
		t.Errorf("ring got %+v, want three stdout lines ending in last", lines)
	}
}

func TestLineWriterCapsLongLines(t *testing.T) {
	l := newServerLog(nil)
	w := l.writer("stderr")
	long := strings.Repeat("x", maxServerLogLine+100) + "\n"
	if _, err := w.Write([]byte(long)); err != nil {
		t.Fatalf("Write got %v", err)
	}
	lines := l.Lines(0)
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1", len(lines))
	}
	if !strings.HasSuffix(lines[0].Text, " [truncated]") || len(lines[0].Text) > maxServerLogLine+len(" [truncated]") {
		t.Errorf("long line not capped: len %d", len(lines[0].Text))
	}
}

func TestServerLogRingIsBounded(t *testing.T) {
	l := newServerLog(nil)
	for i := 0; i < serverLogCap+50; i++ {
		l.add("stdout", "line")
	}
	lines := l.Lines(0)
	if len(lines) != serverLogCap {
		t.Fatalf("got %d lines, want the cap %d", len(lines), serverLogCap)
	}
	if lines[len(lines)-1].Seq != uint64(serverLogCap+50) {
		t.Errorf("newest seq got %d, want %d", lines[len(lines)-1].Seq, serverLogCap+50)
	}
}

func TestRedactServerLine(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{name: "equals", in: "token=abc123 ok", want: "token=[redacted] ok"},
		{name: "json", in: `{"password": "hunter2", "user": "ann"}`, want: `{"password": "[redacted]", "user": "ann"}`},
		{name: "header", in: "Authorization: Bearer sk-live-9", want: "Authorization: [redacted]"},
		{name: "cookie", in: "Cookie: session=zz; theme=dark", want: "Cookie: [redacted]; theme=dark"},
		{name: "whole word only", in: "tokenizer=bpe", want: "tokenizer=bpe"},
		{name: "plain", in: "server listening", want: "server listening"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactServerLine(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSinceReturnsOnlyNewLines(t *testing.T) {
	l := newServerLog(nil)
	l.add("stdout", "old")
	mark := l.Mark()
	l.add("stderr", "panic: boom")
	got := l.Since(mark, 0)
	if len(got) != 1 || got[0].Text != "panic: boom" {
		t.Errorf("Since got %+v, want only the line after the mark", got)
	}
}

func TestStartupExitReportsPanicAndNeverWaitsForTimeout(t *testing.T) {
	u := newUpstreamManager("", "")
	u.logs = newServerLog(io.Discard)
	mark := u.logs.Mark()
	w := u.logs.writer("stderr")
	_, _ = w.Write([]byte("panic: FW-SEC-RAW-CSS-ESCAPE in probe\ngoroutine 1 [running]:\n"))
	_ = w.Close()

	exited := make(chan struct{})
	close(exited)
	exitErr := errors.New("exit status 2")
	next := upstreamProc{addr: "127.0.0.1:1", exited: exited, exitErr: &exitErr, mark: mark}

	err := u.activate(context.Background(), next, func(ctx context.Context, addr string) bool {
		return waitReadyOrExit(ctx, addr, upstreamReadyTimeout, exited)
	})
	if err == nil {
		t.Fatal("activate got nil, want the startup failure")
	}
	for _, want := range []string{"exited during startup", "exit status 2", "panic: FW-SEC-RAW-CSS-ESCAPE in probe"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err.Error(), want)
		}
	}
	if msg := u.StartupFailure(); msg != "" {
		t.Errorf("StartupFailure got %q before any StartOrRestart recorded it, want empty", msg)
	}
}

func TestStartupFailureHandlerServes500WithFailure(t *testing.T) {
	u := newUpstreamManager("", "")
	u.logs = newServerLog(io.Discard)
	u.mu.Lock()
	u.startErr = "upstream server exited during startup: exit status 2\npanic: boom"
	u.mu.Unlock()

	s := &Server{upstream: u}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("next handler ran; a page request must get the failure instead")
	})
	h := s.buildFailureHandler(next, "", "")

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("got status %d, want 500", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "panic: boom") {
		t.Errorf("body %q does not carry the panic", rec.Body.String())
	}
}
