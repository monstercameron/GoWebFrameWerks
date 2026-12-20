// Package wireadapter runs the trusted, installed fw-wire helper.
package wireadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unicode/utf8"
)

const (
	maxInputSize  = 1 << 20
	maxOutputSize = 2 << 20

	defaultTimeout = 15 * time.Second
	applyTimeout   = 130 * time.Second
	// waitDelay bounds the wait for the output pipes after the helper exits or
	// is killed, which a process started by the helper could otherwise hold open.
	waitDelay = time.Second
)

var (
	// ErrInvalidRequest reports that Run rejected its arguments, or that the
	// helper rejected the request and exited with status 2.
	ErrInvalidRequest = errors.New("wire helper request is invalid")
	// ErrUnavailable reports that the helper could not be run, did not finish in
	// time, reported itself unavailable, or broke the response protocol.
	ErrUnavailable = errors.New("wire helper is unavailable")
)

// Run invokes the operator-selected fw-wire helper and returns its JSON data,
// which is an array for migrate-plan and an object for every other operation.
// The helper receives only the protocol arguments and operation-specific secret.
// It is stopped after 15 seconds, or 130 seconds for migrate-apply, or sooner
// when ctx ends.
func Run(ctx context.Context, executable, operation string, input []byte) (json.RawMessage, error) {
	if ctx == nil || !filepath.IsAbs(executable) || !validOperation(operation) || len(input) > maxInputSize {
		return nil, ErrInvalidRequest
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout(operation))
	defer cancel()

	stdout := new(limitedBuffer)
	cmd := exec.CommandContext(ctx, executable, "v1", operation)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stdout = stdout
	cmd.Stderr = io.Discard
	cmd.Env = helperEnv(operation)
	cmd.WaitDelay = waitDelay

	err := cmd.Run()
	if stdout.overflow || ctx.Err() != nil {
		return nil, ErrUnavailable
	}

	envelope, parseErr := parseEnvelope(stdout.buf.Bytes())
	if parseErr != nil {
		return nil, ErrUnavailable
	}
	if envelope.ok {
		if err != nil || !validData(operation, envelope.data) {
			return nil, ErrUnavailable
		}
		return envelope.data, nil
	}
	if envelope.failure == "invalid_request" && exitCode(err) == 2 {
		return nil, ErrInvalidRequest
	}
	return nil, ErrUnavailable
}

func validOperation(operation string) bool {
	switch operation {
	case "check", "status", "migrate-plan", "migrate-apply":
		return true
	default:
		return false
	}
}

func operationTimeout(operation string) time.Duration {
	if operation == "migrate-apply" {
		return applyTimeout
	}
	return defaultTimeout
}

// validData reports whether data, a valid JSON value without leading space, has
// the type that operation returns.
func validData(operation string, data json.RawMessage) bool {
	want := byte('{')
	if operation == "migrate-plan" {
		want = '['
	}
	return len(data) > 0 && data[0] == want
}

func helperEnv(operation string) []string {
	env := make([]string, 0, 7)
	for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	secret := ""
	switch operation {
	case "status":
		secret = "WIRE_STATUS_TOKEN"
	case "migrate-apply":
		secret = "WIRE_MIGRATION_DSN"
	}
	if secret != "" {
		if value, ok := os.LookupEnv(secret); ok {
			env = append(env, secret+"="+value)
		}
	}
	return env
}

type response struct {
	ok      bool
	data    json.RawMessage
	failure string
}

var errInvalidEnvelope = errors.New("invalid envelope")

func parseEnvelope(data []byte) (response, error) {
	var result response
	if !utf8.Valid(data) {
		return response{}, errInvalidEnvelope
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return response{}, errInvalidEnvelope
	}
	seen := make(map[string]bool, 4)
	for decoder.More() {
		token, err = decoder.Token()
		if err != nil {
			return response{}, errInvalidEnvelope
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return response{}, errInvalidEnvelope
		}
		seen[key] = true
		switch key {
		case "version":
			var version int
			if err := decoder.Decode(&version); err != nil || version != 1 {
				return response{}, errInvalidEnvelope
			}
		case "ok":
			var value *bool
			if err := decoder.Decode(&value); err != nil || value == nil {
				return response{}, errInvalidEnvelope
			}
			result.ok = *value
		case "data":
			if err := decoder.Decode(&result.data); err != nil {
				return response{}, errInvalidEnvelope
			}
		case "error":
			if err := decoder.Decode(&result.failure); err != nil {
				return response{}, errInvalidEnvelope
			}
		default:
			return response{}, errInvalidEnvelope
		}
	}
	token, err = decoder.Token()
	if err != nil || token != json.Delim('}') {
		return response{}, errInvalidEnvelope
	}
	if _, err := decoder.Token(); err != io.EOF {
		return response{}, errInvalidEnvelope
	}
	// A success carries data and no error; a failure carries error and no data.
	if !seen["version"] || !seen["ok"] || seen["data"] != result.ok || seen["error"] == result.ok {
		return response{}, errInvalidEnvelope
	}
	if !result.ok && result.failure != "invalid_request" && result.failure != "unavailable" {
		return response{}, errInvalidEnvelope
	}
	return result, nil
}

func exitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// limitedBuffer keeps at most maxOutputSize bytes. The buffer is a named field
// so that io.Copy cannot reach bytes.Buffer.ReadFrom and bypass the limit.
type limitedBuffer struct {
	buf      bytes.Buffer
	overflow bool
}

// Write stores what fits and reports all of p as written, so that the helper is
// not blocked on a full pipe.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := maxOutputSize - b.buf.Len()
	if len(p) > remaining {
		b.overflow = true
		_, _ = b.buf.Write(p[:remaining]) // bytes.Buffer.Write returns a nil error.
		return len(p), nil
	}
	return b.buf.Write(p)
}
