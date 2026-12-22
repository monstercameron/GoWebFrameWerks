//go:build !js || !wasm

package main

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/mcp"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/examples/feedcommit"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgapproval"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pggrant"
	"github.com/monstercameron/GoWebFrameWire/wire"

	"app/shared"
)

type postArgs struct {
	FeedID string `json:"feed_id"`
	Body   string `json:"body"`
}

type readArgs struct {
	FeedID string `json:"feed_id"`
}

type readResult struct {
	Posts []string `json:"posts"`
}

// operationID is stable across retries of one agent's post.
func operationID(p identity.Principal, post feedcommit.Post) string {
	sum := sha([]byte(p.GrantID + "\x00" + post.FeedID + "\x00" + string(post.Body)))
	return "post-" + hex.EncodeToString(sum[:16])
}

// newMCP exposes the read query and the approved post action as tools on a
// dedicated bearer-only Wire server.
func newMCP(service *Service, commit *feedcommit.Service) (*wire.Server, http.Handler, error) {
	registry := rpc.NewRegistry()
	post := rpc.Action[feedcommit.Post, feedcommit.Result](registry, "feed.Post")
	read := rpc.Query[shared.FeedArgs, shared.FeedPage](registry, "feed.read")
	scoped := func(scope string) wire.Admission {
		return func(_ context.Context, p identity.Principal) identity.Outcome {
			if !p.Delegated || !contains(p.Scopes, scope) {
				return identity.Deny("")
			}
			return identity.Allow()
		}
	}
	// permitted applies the service's resource check to a delegated post.
	permitted := func(ctx context.Context, in feedcommit.Post) (identity.Principal, error) {
		return service.caller(ctx, in.FeedID, "feed:write")
	}
	server, err := wire.New(
		wire.WithAuthenticator(mcpURL(), authenticator{pool: service.pool}),
		wire.WithRegistry(registry),
		wire.WithProcedure(post, func(ctx context.Context, in feedcommit.Post) (feedcommit.Result, error) {
			caller, err := permitted(ctx, in)
			if err != nil {
				return feedcommit.Result{}, err
			}
			reference, ok := mcp.ApprovalReference(ctx)
			if !ok {
				return feedcommit.Result{}, errors.New("missing approval reference")
			}
			return commit.Resume(ctx, caller, reference, operationID(caller, in), in)
		}, scoped("feed:write")),
		wire.WithProcedure(read, func(ctx context.Context, in shared.FeedArgs) (shared.FeedPage, error) {
			return service.List(ctx, in.FeedID)
		}, scoped("feed:read")),
	)
	if err != nil {
		return nil, nil, err
	}
	resource, err := url.Parse(mcpURL())
	if err != nil {
		return nil, nil, err
	}
	adapter, err := mcp.New(server, mcp.ResourceConfig{
		URL: resource, ApplicationAudience: origin(), Issuers: []string{issuer()}, AllowMissingOrigin: true,
	},
		mcp.WithActionTool(post, "feed_post", "feed:write", origin()+"/approve", mcp.ActionBinding[feedcommit.Post]{
			Prepare: func(ctx context.Context, in feedcommit.Post) (string, error) {
				caller, err := permitted(ctx, in)
				if err != nil {
					return "", err
				}
				return commit.Prepare(ctx, caller, operationID(caller, in), in)
			},
			Resume: func(ctx context.Context, in feedcommit.Post, reference string) error {
				caller, err := permitted(ctx, in)
				if err != nil {
					return err
				}
				_, err = commit.CheckApproval(ctx, caller, reference, operationID(caller, in), in)
				return err
			},
		}, func(_ context.Context, in postArgs) (feedcommit.Post, error) {
			return feedcommit.Post{FeedID: in.FeedID, Body: []byte(in.Body)}, nil
		}, func(_ context.Context, out feedcommit.Result) (string, error) { return string(out.PublicBytes), nil }),
		mcp.WithQueryTool(read, "feed_read", "feed:read",
			func(_ context.Context, in readArgs) (shared.FeedArgs, error) {
				return shared.FeedArgs{FeedID: in.FeedID}, nil
			},
			func(_ context.Context, page shared.FeedPage) (readResult, error) {
				out := readResult{Posts: []string{}}
				for _, post := range page.Posts {
					out.Posts = append(out.Posts, post.Body)
				}
				return out, nil
			}),
	)
	if err != nil {
		return nil, nil, err
	}
	return server, adapter.Handler(), nil
}

// approvalPage is Wire's human review page. Only the signed-in user's own
// session can confirm a delegated post.
func approvalPage(service *Service, sessions sessions) (http.Handler, error) {
	approvals, err := pgapproval.New(service.pool)
	if err != nil {
		return nil, err
	}
	grants, err := pggrant.New(service.pool)
	if err != nil {
		return nil, err
	}
	application := "feed-app:" + mcpURL()
	csrf := func(r *http.Request) (string, error) {
		cookie, err := r.Cookie(cookieName)
		if err != nil {
			return "", identity.Unauthenticated().Err()
		}
		return base64.RawURLEncoding.EncodeToString(mac([]byte("csrf\x00" + cookie.Value))), nil
	}
	return pgapproval.NewPage(pgapproval.PageConfig{
		Store: approvals, Origin: origin(), Application: application, Audience: origin(),
		Authenticate: sessions.principal,
		CheckGrant: func(ctx context.Context, p identity.Principal, approval pgapproval.Approval) error {
			agent := identity.Principal{
				Tenant: p.Tenant, Subject: p.Subject, Issuer: p.Issuer, Audience: mcpURL(),
				ClientID: approval.Key.Client, GrantID: approval.GrantID, Revision: approval.Revision, Delegated: true,
			}
			revision, err := grants.Revision(ctx, agent)
			if err != nil {
				return err
			}
			if revision != approval.Revision || approval.Key.Method != "feed.Post" {
				return identity.Deny("").Err()
			}
			return nil
		},
		IssueCSRF: func(_ context.Context, r *http.Request) (string, error) { return csrf(r) },
		ValidateCSRF: func(_ context.Context, r *http.Request, token string) error {
			want, err := csrf(r)
			if err != nil || !hmac.Equal([]byte(want), []byte(token)) {
				return identity.Deny("").Err()
			}
			return nil
		},
		ProjectReview: func(_ context.Context, _ pgapproval.Approval, input []byte) (pgapproval.Review, error) {
			var post struct {
				FeedID string `json:"feed_id"`
				Body   []byte `json:"body"`
			}
			if err := json.Unmarshal(input, &post); err != nil {
				return pgapproval.Review{}, err
			}
			return pgapproval.Review{Title: "Approve a post", Target: "/feeds/" + post.FeedID, Summary: string(post.Body)}, nil
		},
	})
}
