//go:build !js || !wasm

package fwlog

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
)

var nativeConsoleMu sync.Mutex

func discoverPlatformOptions(_, _, _ *string, _ *func() string) {}

func installPlatformHooks(_ *BrowserHandler) func() { return nil }

func writeConsole(w io.Writer, _ slog.Level, payload []byte) {
	if w == nil {
		w = os.Stderr
	}
	line := make([]byte, len(payload)+1)
	copy(line, payload)
	line[len(payload)] = '\n'

	nativeConsoleMu.Lock()
	_, _ = w.Write(line)
	nativeConsoleMu.Unlock()
}

func defaultTransport(endpoint string, payload []byte) error {
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil
	}
	resp, err := http.Post(endpoint, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("fwlog: post %s: %w", endpoint, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("fwlog: post %s: unexpected status %d", endpoint, resp.StatusCode)
	}
	return nil
}
