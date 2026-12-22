//go:build !js || !wasm

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"slices"

	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgevent"

	"app/shared"
)

func sha(b []byte) [32]byte { return sha256.Sum256(b) }

// postEvent has the shape feedcommit publishes, so one reader sees both.
type postEvent struct {
	PostID string `json:"post_id"`
}

// Service is the one feed service behind SSR, HTTP RPC, gRPC and MCP.
type Service struct {
	pool  *sql.DB
	topic *pgevent.Topic[postEvent]
}

func newService(pool *sql.DB) (*Service, error) {
	topic, err := pgevent.New[postEvent](pool)
	if err != nil {
		return nil, err
	}
	return &Service{pool: pool, topic: topic}, nil
}

// authorize is the resource check of every transport: the caller needs the
// scope and membership of the named feed.
func (s *Service) authorize(ctx context.Context, p identity.Principal, feed, scope string) error {
	if !slices.Contains(p.Scopes, scope) {
		return identity.Deny("").Err()
	}
	var member bool
	err := s.pool.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM feed_members WHERE tenant = $1 AND subject = $2 AND feed_id = $3)`,
		p.Tenant, p.Subject, feed).Scan(&member)
	if err != nil {
		return identity.Unavailable().Err()
	}
	if !member {
		return identity.Deny("").Err()
	}
	return nil
}

func (s *Service) caller(ctx context.Context, feed, scope string) (identity.Principal, error) {
	p, ok := identity.From(ctx)
	if !ok {
		return identity.Principal{}, identity.Unauthenticated().Err()
	}
	return p, s.authorize(ctx, p, feed, scope)
}

// List reads one feed for the caller on ctx.
func (s *Service) List(ctx context.Context, feed string) (shared.FeedPage, error) {
	p, err := s.caller(ctx, feed, "feed:read")
	if err != nil {
		return shared.FeedPage{}, err
	}
	page := shared.FeedPage{FeedID: feed, Posts: []shared.FeedEvent{}}
	for {
		events, err := s.topic.Read(ctx, p.Tenant+"/"+feed, page.Cursor, pgevent.MaxPageSize)
		if err != nil {
			return shared.FeedPage{}, err
		}
		for _, event := range events {
			post, err := s.post(ctx, p.Tenant, event)
			if err != nil {
				return shared.FeedPage{}, err
			}
			page.Posts, page.Cursor = append(page.Posts, post), event.Sequence
		}
		if len(events) < pgevent.MaxPageSize {
			return page, nil
		}
	}
}

func (s *Service) post(ctx context.Context, tenantID string, event pgevent.Event[postEvent]) (shared.FeedEvent, error) {
	var body []byte
	err := s.pool.QueryRowContext(ctx, `SELECT body FROM feed_posts WHERE tenant = $1 AND post_id = $2`, tenantID, event.Value.PostID).Scan(&body)
	return shared.FeedEvent{Sequence: event.Sequence, PostID: event.Value.PostID, Body: string(body)}, err
}

// Publish writes one post and its event once per PostID.
func (s *Service) Publish(ctx context.Context, in shared.PublishArgs) (shared.FeedEvent, error) {
	p, err := s.caller(ctx, in.FeedID, "feed:write")
	if err != nil {
		return shared.FeedEvent{}, err
	}
	if in.PostID == "" || in.Body == "" || len(in.Body) > 4096 {
		return shared.FeedEvent{}, errors.New("a post needs an ID and a body")
	}
	sequence, err := s.write(ctx, p.Tenant, in.FeedID, in.PostID, in.Body)
	return shared.FeedEvent{Sequence: sequence, PostID: in.PostID, Body: in.Body}, err
}

func (s *Service) write(ctx context.Context, tenantID, feed, id, body string) (uint64, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	inserted, err := tx.ExecContext(ctx, `INSERT INTO feed_posts (tenant, feed_id, post_id, body) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		tenantID, feed, id, []byte(body))
	if err != nil {
		return 0, err
	}
	if n, err := inserted.RowsAffected(); err != nil || n == 0 {
		return 0, err
	}
	event, err := s.topic.Publish(ctx, tx, tenantID+"/"+feed, postEvent{PostID: id})
	if err != nil {
		return 0, err
	}
	return event.Sequence, tx.Commit()
}

// Watch delivers every event after the cursor, in order, until ctx ends.
func (s *Service) Watch(ctx context.Context, in shared.WatchArgs, send func(shared.FeedEvent) error) error {
	p, err := s.caller(ctx, in.FeedID, "feed:read")
	if err != nil {
		return err
	}
	return pgevent.Subscribe(ctx, s.topic, p.Tenant+"/"+in.FeedID, in.After, func(ctx context.Context, event pgevent.Event[postEvent]) error {
		post, err := s.post(ctx, p.Tenant, event)
		if err != nil {
			return err
		}
		return send(post)
	}, nil, 100*pollUnit)
}
