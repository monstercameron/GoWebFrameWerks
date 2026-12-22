//go:build !js || !wasm

package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgapproval"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgevent"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pggrant"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgjob"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgreplay"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgsession"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/postgres"
)

// Two feeds: the signed-in user is a member of team and not of private.
const (
	tenant  = "tenant-1"
	subject = "alice"
)

var schema = []string{
	pggrant.Schema, pgapproval.Schema, pgreplay.Schema, pgevent.HeadSchema, pgevent.EventSchema,
	pgjob.Schema, pgjob.DueIndex, pgsession.Schema,
	`CREATE TABLE feed_posts (tenant text NOT NULL, feed_id text NOT NULL, post_id text NOT NULL, body bytea NOT NULL, PRIMARY KEY (tenant, post_id))`,
	`CREATE TABLE feed_members (tenant text NOT NULL, subject text NOT NULL, feed_id text NOT NULL, PRIMARY KEY (tenant, subject, feed_id))`,
	`CREATE TABLE feed_agents (token_hash text PRIMARY KEY, client_id text NOT NULL, grant_id text NOT NULL, revision bigint NOT NULL,
		audience text NOT NULL, scopes text NOT NULL, expires_at timestamptz NOT NULL)`,
	`CREATE TABLE feed_summaries (post_id text PRIMARY KEY)`,
	`CREATE TABLE suggest_gate (permits integer NOT NULL)`,
	`INSERT INTO suggest_gate (permits) VALUES (0)`,
}

// migrate installs the schema and seeds the feeds and the delegated agents.
// Each agent is "audience,client,scopes,token", one per line.
func migrate(ctx context.Context, dsn, seed string) error {
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	for _, statement := range schema {
		if _, err := pool.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if _, err := pool.ExecContext(ctx, `INSERT INTO feed_members VALUES ($1, $2, 'team')`, tenant, subject); err != nil {
		return err
	}
	if err := publishSeed(ctx, pool, "team", "seed-team", "Welcome to the shared feed."); err != nil {
		return err
	}
	if err := publishSeed(ctx, pool, "private", "seed-private", "Board minutes, members only."); err != nil {
		return err
	}
	grants, err := pggrant.New(pool)
	if err != nil {
		return err
	}
	for _, line := range strings.Fields(seed) {
		parts := strings.Split(line, ",")
		audience, client, scopes, token := parts[0], parts[1], parts[2], parts[3]
		grant := pggrant.Grant{
			Tenant: tenant, Subject: subject, Issuer: issuer(), Audience: audience,
			ClientID: client, GrantID: "grant-" + client, ExpiresAt: time.Now().Add(time.Hour),
		}
		revision, err := grants.Provision(ctx, grant, 0)
		if err != nil {
			return err
		}
		if _, err := pool.ExecContext(ctx, `INSERT INTO feed_agents VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			tokenHash(token), client, grant.GrantID, int64(revision), audience, scopes, grant.ExpiresAt); err != nil {
			return err
		}
	}
	return nil
}

func publishSeed(ctx context.Context, pool *sql.DB, feed, id, body string) error {
	s, err := newService(pool)
	if err != nil {
		return err
	}
	_, err = s.write(ctx, tenant, feed, id, body)
	return err
}

func tokenHash(token string) string {
	sum := sha([]byte(token))
	return hex.EncodeToString(sum[:])
}

// agent resolves a delegated bearer token for one audience.
func agent(ctx context.Context, pool *sql.DB, token, audience string) (identity.Principal, identity.Outcome) {
	var p identity.Principal
	var scopes string
	var revision int64
	err := pool.QueryRowContext(ctx, `SELECT client_id, grant_id, revision, scopes, expires_at FROM feed_agents
		WHERE token_hash = $1 AND audience = $2`, tokenHash(token), audience).Scan(&p.ClientID, &p.GrantID, &revision, &scopes, &p.ExpiresAt)
	switch {
	case err == sql.ErrNoRows:
		return identity.Principal{}, identity.Unauthenticated()
	case err != nil:
		return identity.Principal{}, identity.Unavailable()
	}
	p.Subject, p.Tenant, p.Issuer, p.Audience = subject, tenant, issuer(), audience
	p.Revision, p.Scopes, p.Delegated = uint64(revision), strings.Split(scopes, "+"), true
	return p, identity.Allow()
}
