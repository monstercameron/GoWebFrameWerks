//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestBugfixIssue9BatchRejectsStreamItems covers #9 NC-01: a batch item that
// names a Stream procedure must fail as a bad item instead of being run through
// the streaming handler, which holds the whole batch until the request ends.
func TestBugfixIssue9BatchRejectsStreamItems(t *testing.T) {
	reg := NewRegistry()
	ticks := Stream[string, string](reg, "bugfix.issue9.ticks")
	HandleStream(reg, ticks, func(ctx context.Context, _ string, _ *StreamWriter[string]) error {
		<-ctx.Done()
		return ctx.Err()
	})
	batch := BatchHandler(reg, BatchOptions{MaxBatchSize: 3})

	raw, _ := json.Marshal([]BatchRequest{
		{ID: "1", Procedure: "bugfix.issue9.ticks", Input: json.RawMessage(`"x"`)},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/batch", bytes.NewReader(raw)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	batch.ServeHTTP(rec, req)

	var resps []BatchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resps); err != nil || len(resps) != 1 {
		t.Fatalf("batch body = %q, want one response item (err=%v)", rec.Body.String(), err)
	}
	if resps[0].Status != http.StatusBadRequest {
		t.Fatalf("stream item status = %d, want %d", resps[0].Status, http.StatusBadRequest)
	}
}
