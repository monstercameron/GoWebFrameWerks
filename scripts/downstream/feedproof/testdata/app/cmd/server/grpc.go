//go:build !js || !wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWire/draft"
	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"app/shared"
)

var pollUnit = time.Millisecond

type codec struct{}

func (codec) Marshal(v any) ([]byte, error)      { return json.Marshal(v) }
func (codec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
func (codec) Name() string                       { return "proto" }

func grpcError(err error) error {
	var refused interface{ HTTPStatus() int }
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused) && refused.HTTPStatus() == http.StatusForbidden:
		return status.Error(codes.PermissionDenied, "access denied")
	case errors.As(err, &refused) && refused.HTTPStatus() == http.StatusUnauthorized:
		return status.Error(codes.Unauthenticated, "authentication required")
	default:
		return status.Error(codes.Unavailable, "unavailable")
	}
}

// grpcService serves the feed to native clients and to the tunnel. draining
// ends the long-lived streams so that a subscriber moves to another instance.
type grpcService struct {
	wire     *wire.Server
	service  *Service
	draining context.Context
}

type methodKey struct{}

// identify verifies the bearer credential with the gRPC service's own Wire
// server, which puts the principal on the context for the service.
func (g grpcService) identify(ctx context.Context, method string) (context.Context, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	header := http.Header{"Authorization": md.Get("authorization")}
	credential, err := identity.NewCredential(header)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}
	verified, err := g.wire.Authenticate(context.WithValue(ctx, methodKey{}, method), credential, grpcAudience)
	if err != nil {
		return nil, grpcError(err)
	}
	return verified, nil
}

// grpcAuthenticator accepts the tunnel's method-bound credential or a
// delegated token issued for the gRPC audience.
type grpcAuthenticator struct{ service *Service }

func (a grpcAuthenticator) Authenticate(ctx context.Context, credential identity.Credential, audience string) (identity.Principal, identity.Outcome) {
	token, _ := strings.CutPrefix(credential.Header().Get("Authorization"), "Bearer ")
	if strings.HasPrefix(token, "svc.") {
		method, _ := ctx.Value(methodKey{}).(string)
		p, ok := verifyService(token, method)
		if !ok {
			return identity.Principal{}, identity.Unauthenticated()
		}
		p.Audience = audience
		return p, identity.Allow()
	}
	return agent(ctx, a.service.pool, token, audience)
}

func unary[In, Out any](g grpcService, name string, handle func(context.Context, In) (Out, error)) grpc.MethodDesc {
	return grpc.MethodDesc{MethodName: name, Handler: func(_ any, ctx context.Context, decode func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
		ctx, err := g.identify(ctx, "/feed.v1.Feed/"+name)
		if err != nil {
			return nil, err
		}
		var in In
		if err := decode(&in); err != nil {
			return nil, err
		}
		out, err := handle(ctx, in)
		if err != nil {
			return nil, grpcError(err)
		}
		return out, nil
	}}
}

func serverStream[In any](g grpcService, name string, handle func(context.Context, In, grpc.ServerStream) error) grpc.StreamDesc {
	return grpc.StreamDesc{StreamName: name, ServerStreams: true, Handler: func(_ any, stream grpc.ServerStream) error {
		ctx, err := g.identify(stream.Context(), "/feed.v1.Feed/"+name)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(g.draining, cancel)()
		var in In
		if err := stream.RecvMsg(&in); err != nil {
			return err
		}
		err = handle(ctx, in, stream)
		if g.draining.Err() != nil {
			return status.Error(codes.Unavailable, "server draining")
		}
		return grpcError(err)
	}}
}

func newGRPC(g grpcService, certFile, keyFile string) (*grpc.Server, error) {
	creds, err := credentials.NewServerTLSFromFile(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	server := grpc.NewServer(grpc.Creds(creds), grpc.ForceServerCodec(codec{}))
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: "feed.v1.Feed",
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{
			unary(g, "List", func(ctx context.Context, in shared.FeedArgs) (shared.FeedPage, error) {
				return g.service.List(ctx, in.FeedID)
			}),
			unary(g, "Publish", g.service.Publish),
		},
		Streams: []grpc.StreamDesc{
			serverStream(g, "Watch", func(ctx context.Context, in shared.WatchArgs, stream grpc.ServerStream) error {
				return g.service.Watch(ctx, in, func(e shared.FeedEvent) error { return stream.SendMsg(e) })
			}),
			serverStream(g, "Suggest", g.suggest),
		},
	}, &g)
	return server, nil
}

// suggest streams one deterministic suggestion through Wire's bounded draft
// stream. With FEED_SUGGEST_GATE set it waits after the first preview until a
// permit is granted in the database, so a test can edit while it streams.
func (g grpcService) suggest(ctx context.Context, in shared.SuggestArgs, out grpc.ServerStream) error {
	p, ok := identity.From(ctx)
	if !ok {
		return identity.Unauthenticated().Err()
	}
	if err := g.service.authorize(ctx, p, in.FeedID, "feed:write"); err != nil {
		return err
	}
	candidate := "Reviewed: " + strings.TrimSpace(in.Body)
	stream, err := draft.New("suggest", 0, draft.Limits{MaxChunks: 8, MaxBytes: 16 << 10}, func(ctx context.Context, emit func(shared.SuggestEvent, int) error) error {
		if err := emit(shared.SuggestEvent{Preview: "Reviewed:"}, len("Reviewed:")); err != nil {
			return err
		}
		if os.Getenv("FEED_SUGGEST_GATE") != "" {
			if err := g.takePermit(ctx); err != nil {
				return err
			}
		}
		rest := " " + strings.TrimSpace(in.Body)
		if err := emit(shared.SuggestEvent{Preview: rest}, len(rest)); err != nil {
			return err
		}
		return emit(shared.SuggestEvent{Candidate: candidate, Done: true}, len(candidate))
	})
	if err != nil {
		return err
	}
	return stream.Run(ctx, func(event draft.Event[shared.SuggestEvent]) error { return out.SendMsg(event.Value) })
}

func (g grpcService) takePermit(ctx context.Context) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		result, err := g.service.pool.ExecContext(ctx, `UPDATE suggest_gate SET permits = permits - 1 WHERE permits > 0`)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n > 0 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
