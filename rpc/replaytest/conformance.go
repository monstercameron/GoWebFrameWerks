//go:build !js || !wasm

// Package replaytest holds the conformance suite for rpc.ReplayStore
// implementations. A database provider runs it from its own test against a
// fresh store; it is native-only and nothing in a client bundle imports it.
package replaytest

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

// Conformance runs every ReplayStore contract check as a subtest. newStore
// must return an empty store each call; restart, when non-nil, returns a new
// store handle over the same durable data to prove commits survive a restart
// (pass nil to skip that check for stores that are in-memory only).
func Conformance(t *testing.T, newStore func(t *testing.T) rpc.ReplayStore, restart func(t *testing.T, s rpc.ReplayStore) rpc.ReplayStore) {
	t.Helper()
	t.Run("RacingClaims", func(t *testing.T) { racingClaims(t, newStore(t)) })
	t.Run("RollbackFreesClaim", func(t *testing.T) { rollbackFrees(t, newStore(t)) })
	t.Run("CommitReplays", func(t *testing.T) { commitReplays(t, newStore(t), nil) })
	if restart != nil {
		t.Run("RestartReplays", func(t *testing.T) { commitReplays(t, newStore(t), restart) })
	}
	t.Run("ChangedDigestConflicts", func(t *testing.T) { changedDigest(t, newStore(t)) })
	t.Run("ExpiredCanBeClaimed", func(t *testing.T) { expired(t, newStore(t)) })
	t.Run("SubjectIsolation", func(t *testing.T) { subjectIsolation(t, newStore(t)) })
}

func testKey(op string) rpc.ReplayKey {
	return rpc.ReplayKey{Application: "app", Tenant: "tenant", Issuer: "issuer", Subject: "alice", Client: "client", Delegation: "user", Method: "POST /charge", OperationID: op}
}

func future() time.Time { return time.Now().Add(time.Hour) }

func claim(t *testing.T, s rpc.ReplayStore, k rpc.ReplayKey, payload string, exp time.Time) rpc.ReplayOutcome {
	t.Helper()
	out, err := s.Claim(context.Background(), k, rpc.ReplayDigest([]byte(payload)), exp)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	return out
}

func commit(t *testing.T, c rpc.ReplayClaim, r rpc.ReplayResult) {
	t.Helper()
	ctx := context.Background()
	if err := c.Complete(ctx, r); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if err := c.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
}

func racingClaims(t *testing.T, s rpc.ReplayStore) {
	const n = 8
	k := testKey("race")
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins []rpc.ReplayClaim
	)
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			out, err := s.Claim(context.Background(), k, rpc.ReplayDigest([]byte("p")), future())
			if err != nil {
				t.Errorf("Claim() error = %v", err)
				return
			}
			if out.State == rpc.ReplayAcquired {
				mu.Lock()
				wins = append(wins, out.Claim)
				mu.Unlock()
			} else if out.State != rpc.ReplayInFlight {
				t.Errorf("loser state got %v, want ReplayInFlight", out.State)
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(wins) != 1 {
		t.Fatalf("winners got %v, want 1", len(wins))
	}
	_ = wins[0].Rollback(context.Background())
}

func rollbackFrees(t *testing.T, s rpc.ReplayStore) {
	k := testKey("rollback")
	first := claim(t, s, k, "p", future())
	if first.State != rpc.ReplayAcquired {
		t.Fatalf("first state got %v, want acquired", first.State)
	}
	if got := claim(t, s, k, "p", future()).State; got != rpc.ReplayInFlight {
		t.Fatalf("second state got %v, want in flight", got)
	}
	if err := first.Claim.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	again := claim(t, s, k, "p", future())
	if again.State != rpc.ReplayAcquired {
		t.Fatalf("state after rollback got %v, want acquired", again.State)
	}
	_ = again.Claim.Rollback(context.Background())
}

func commitReplays(t *testing.T, s rpc.ReplayStore, restart func(*testing.T, rpc.ReplayStore) rpc.ReplayStore) {
	k := testKey("commit")
	first := claim(t, s, k, "p", future())
	if first.State != rpc.ReplayAcquired {
		t.Fatalf("first state got %v, want acquired", first.State)
	}
	want := rpc.ReplayResult{Version: 3, Status: 200, PublicBytes: []byte("receipt"), GrantDigest: rpc.ReplayDigest([]byte("g")), ApprovalDigest: rpc.ReplayDigest([]byte("a")), ExpiresAt: future()}
	commit(t, first.Claim, want)
	if restart != nil {
		s = restart(t, s)
	}
	got := claim(t, s, k, "p", future())
	if got.State != rpc.ReplayReplayed || got.Result == nil {
		t.Fatalf("state got %v, want replayed with result", got.State)
	}
	r := got.Result
	if r.Version != want.Version || r.Status != want.Status || !bytes.Equal(r.PublicBytes, want.PublicBytes) || r.GrantDigest != want.GrantDigest || r.ApprovalDigest != want.ApprovalDigest {
		t.Fatalf("replayed result got %+v, want %+v", *r, want)
	}
}

func changedDigest(t *testing.T, s rpc.ReplayStore) {
	k := testKey("digest")
	first := claim(t, s, k, "p1", future())
	if got := claim(t, s, k, "p2", future()).State; got != rpc.ReplayConflict {
		t.Fatalf("in-flight changed payload got %v, want conflict", got)
	}
	commit(t, first.Claim, rpc.ReplayResult{Version: 1, Status: 200, PublicBytes: []byte("x"), ExpiresAt: future()})
	if got := claim(t, s, k, "p2", future()).State; got != rpc.ReplayConflict {
		t.Fatalf("committed changed payload got %v, want conflict", got)
	}
}

func expired(t *testing.T, s rpc.ReplayStore) {
	k := testKey("expired")
	past := time.Now().Add(-time.Second)
	first := claim(t, s, k, "p", past)
	if first.State != rpc.ReplayAcquired {
		t.Fatalf("first state got %v, want acquired", first.State)
	}
	commit(t, first.Claim, rpc.ReplayResult{Version: 1, Status: 200, PublicBytes: []byte("old"), ExpiresAt: past})
	again := claim(t, s, k, "p", future())
	if again.State != rpc.ReplayAcquired {
		t.Fatalf("state after expiry got %v, want acquired", again.State)
	}
	_ = again.Claim.Rollback(context.Background())
}

func subjectIsolation(t *testing.T, s rpc.ReplayStore) {
	alice := testKey("shared-op")
	bob := alice
	bob.Subject = "bob"
	first := claim(t, s, alice, "p", future())
	commit(t, first.Claim, rpc.ReplayResult{Version: 1, Status: 200, PublicBytes: []byte("alice-private"), ExpiresAt: future()})
	got := claim(t, s, bob, "p", future())
	if got.State != rpc.ReplayAcquired || got.Result != nil {
		t.Fatalf("other subject got state %v result %v, want fresh claim", got.State, got.Result)
	}
	_ = got.Claim.Rollback(context.Background())
}
