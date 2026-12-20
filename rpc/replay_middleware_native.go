//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// ReplayScope is what ReplayOptions.Scope returns for one call: the replay
// key, the request payload bytes to digest, and the grant and approval digests
// a stored result must match to be replayed to this caller.
type ReplayScope struct {
	// Key scopes the replay. Its Subject, Tenant and Issuer MUST come from the
	// authenticated identity on ctx, never from request input (headers, body
	// or query): subject isolation depends on it.
	Key            ReplayKey
	Payload        []byte
	GrantDigest    [32]byte
	ApprovalDigest [32]byte
}

// ReplayOptions configures ReplayMiddleware. Scope, Encode and Decode are
// required; a call for which Scope reports false runs without replay.
type ReplayOptions struct {
	// Scope derives the scope of a call, usually from the Idempotency-Key
	// header and the authenticated identity. The key's Subject, Tenant and
	// Issuer MUST be read from the authenticated identity on ctx, never from
	// request input, or one caller could replay another's result. ok=false
	// skips replay for that call.
	Scope func(ctx context.Context, call *Call, in any) (scope ReplayScope, ok bool)
	// Encode turns a handler result into public bytes. Never include private data.
	Encode func(out any) ([]byte, error)
	// Decode rebuilds a handler result from public bytes of the given version.
	Decode func(version uint32, public []byte) (any, error)
	// TTL is how long a committed result stays replayable; zero means forever.
	TTL time.Duration
	// ClaimTTL bounds how long an uncommitted claim blocks others; zero means
	// five minutes.
	ClaimTTL time.Duration
}

// ReplayMiddleware runs each scoped call at most once through store. A repeat
// with the same payload and an unchanged grant and approval gets the stored
// result; a different payload under the same key, or a stored result recorded
// under another grant or approval, is refused with HTTP 409. A call that is
// still in flight elsewhere is refused with 409 too. It is opt-in and leaves
// IdempotencyMiddleware untouched. It panics with FW-RPC-UNREGISTERED when
// store, Scope, Encode or Decode is nil, so a misconfigured opt-in never runs
// handlers unprotected.
func ReplayMiddleware(store ReplayStore, opts ReplayOptions) Middleware {
	if store == nil || opts.Scope == nil || opts.Encode == nil || opts.Decode == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc.ReplayMiddleware arguments", nil))
	}
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			scope, ok := opts.Scope(ctx, call, in)
			if !ok {
				return next(ctx, call, in)
			}
			claimTTL := opts.ClaimTTL
			if claimTTL <= 0 {
				claimTTL = 5 * time.Minute
			}
			out, err := store.Claim(ctx, scope.Key, ReplayDigest(scope.Payload), time.Now().Add(claimTTL))
			if err != nil {
				return nil, err
			}
			switch out.State {
			case ReplayReplayed:
				r := out.Result
				if r == nil || !r.Authorizes(scope.GrantDigest, scope.ApprovalDigest, time.Now()) {
					return nil, replayRefusal("replay result is not available to this caller")
				}
				if r.Status >= 400 {
					return nil, &StatusError{Status: r.Status, Code: replayCode(r), Message: string(r.PublicBytes)}
				}
				return opts.Decode(r.Version, r.PublicBytes)
			case ReplayAcquired:
				return runReplayClaim(ctx, out.Claim, scope, opts, next, call, in)
			case ReplayInFlight:
				return nil, replayRefusal("operation is already in progress")
			default:
				return nil, replayRefusal("operation ID was reused with a different payload")
			}
		}
	}
}

func replayRefusal(msg string) error {
	return &StatusError{Status: http.StatusConflict, Code: string(errcode.RPCBadRequest), Message: msg}
}

func runReplayClaim(ctx context.Context, claim ReplayClaim, scope ReplayScope, opts ReplayOptions, next HandlerFunc, call *Call, in any) (val any, err error) {
	committed := false
	defer func() {
		if !committed {
			// Rollback must run even when the handler panicked or ctx is canceled.
			_ = claim.Rollback(context.WithoutCancel(ctx))
		}
	}()
	val, err = next(ctx, call, in)
	res := ReplayResult{Version: ReplayVersion, GrantDigest: scope.GrantDigest, ApprovalDigest: scope.ApprovalDigest}
	if opts.TTL > 0 {
		res.ExpiresAt = time.Now().Add(opts.TTL)
	}
	if err != nil {
		var se *StatusError
		if !errors.As(err, &se) || se == nil || se.Status < 400 || se.Status >= 500 || idempotencyNeverCached(se.Status) {
			return val, err
		}
		res.Status = se.Status
		res.Code = se.Code
		res.PublicBytes = []byte(strings.TrimSpace(se.Message))
	} else {
		b, encErr := opts.Encode(val)
		if encErr != nil {
			return val, err
		}
		res.Status = http.StatusOK
		res.PublicBytes = b
	}
	cctx := context.WithoutCancel(ctx)
	if cerr := claim.Complete(cctx, res); cerr != nil {
		return val, err
	}
	if cerr := claim.Commit(cctx); cerr == nil {
		committed = true
	}
	return val, err
}

// replayCode returns the stored error code, falling back for results written
// by version 1 stores that did not keep one.
func replayCode(r *ReplayResult) string {
	if r.Code != "" {
		return r.Code
	}
	return string(errcode.RPCBadRequest)
}
