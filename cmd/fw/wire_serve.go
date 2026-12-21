package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

const wireServeStopTimeout = 2 * time.Second

var errWireServeUnavailable = errors.New("wire app is unavailable")

func serveWireApp(ctx context.Context, executable string, document []byte, stdout, stderr io.Writer) error {
	if ctx == nil || !filepath.IsAbs(executable) || stdout == nil || stderr == nil {
		return errWireServeUnavailable
	}
	info, err := os.Stat(executable)
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return errWireServeUnavailable
	}

	cmd := exec.CommandContext(ctx, executable)
	cmd.Stdin = bytes.NewReader(document)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = wireServeEnv(os.Environ())
	// Bound both graceful shutdown and waiting for inherited output pipes.
	// Windows cannot send os.Interrupt with Process.Signal.
	cmd.WaitDelay = wireServeStopTimeout
	if runtime.GOOS != "windows" {
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	}
	// The app and what it starts stop when it does, and with fw.
	tree, err := proctree.New(cmd)
	if err != nil {
		return errWireServeUnavailable
	}
	defer tree.Close()
	if err = tree.Start(); err == nil {
		err = cmd.Wait()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errWireServeUnavailable
	}
	return nil
}

func wireServeEnv(environment []string) []string {
	filtered := make([]string, 0, len(environment))
	for _, entry := range environment {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		switch key {
		case "WIRE_STATUS_TOKEN", "WIRE_MIGRATION_DSN", "FW_WIRE_ADAPTER":
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}
