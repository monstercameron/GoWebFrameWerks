//go:build js && wasm

package ui

import (
	"context"
	"errors"
	"io"
	"strconv"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWire/examples/draftreview"

	"app/shared"
)

// session is the browser-side state: the Wire review editor behind the Widgets
// field, and the live subscription through the grpc-ws tunnel.
type session struct {
	draft                                             *rx.Signal[string]
	suggestion, reviewed, connection, sequences, live *rx.Signal[string]

	ctx      context.Context
	feed     string
	editor   *draftreview.Editor
	reviewOf draftreview.Review
	client   *grpcws.Client
	cursor   uint64
}

func newSession(ctx context.Context, feed string) *session {
	s := &session{
		draft: rx.New(""), suggestion: rx.New(""), reviewed: rx.New(""),
		connection: rx.New("offline"), sequences: rx.New(""), live: rx.New(""),
		ctx: ctx, feed: feed, editor: draftreview.New(ctx, draftreview.Fields{}),
	}
	s.editor.LoadSaved(0, draftreview.Fields{})
	rx.Effect(ctx, func(ctx context.Context, _ *rx.Track) { go s.follow(ctx) })
	return s
}

// follow reads the feed and subscribes after the last delivered event. A
// closed tunnel is dialed again, and the cursor keeps the delivery exact.
func (s *session) follow(ctx context.Context) {
	location := js.Global().Get("location")
	url := "wss://" + location.Get("host").String() + "/_fw/grpc-ws"
	for ctx.Err() == nil {
		if err := s.subscribe(ctx, url); err != nil {
			s.connection.Set("reconnecting")
		}
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (s *session) subscribe(ctx context.Context, url string) error {
	client, err := grpcws.Dial(ctx, url)
	if err != nil {
		return err
	}
	defer func() {
		s.client = nil
		_ = client.Close()
	}()
	page, err := grpcws.Unary(ctx, client, shared.MethodList, shared.FeedArgs{FeedID: s.feed},
		shared.JSON[shared.FeedArgs]{}, shared.JSON[shared.FeedPage]{})
	if err != nil {
		return err
	}
	stream, err := grpcws.OpenServerStream(ctx, client, shared.MethodWatch, shared.WatchArgs{FeedID: s.feed, After: s.cursor},
		shared.JSON[shared.WatchArgs]{}, shared.JSON[shared.FeedEvent]{})
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	s.client = client
	s.connection.Set("live " + strconv.Itoa(len(page.Posts)))
	for {
		event, err := stream.Recv()
		if err != nil {
			return err
		}
		// Every delivery is appended, so a repeated or missing event shows.
		s.cursor = event.Sequence
		s.sequences.Set(s.sequences.Peek() + strconv.FormatUint(event.Sequence, 10) + " ")
		s.live.Set(s.live.Peek() + event.Body + "\n")
	}
}

func (s *session) show() { s.draft.Set(s.editor.Fields().Body) }

func (s *session) edit(value string) {
	s.editor.Edit(draftreview.Fields{Body: value})
	s.reviewed.Set("")
}

// suggest streams one suggestion for the current revision. The editor refuses
// to stage it when the draft changed while it streamed.
func (s *session) suggest() {
	client := s.client
	if client == nil {
		s.suggestion.Set("offline")
		return
	}
	run, revision := s.editor.BeginSuggestion()
	args := shared.SuggestArgs{FeedID: s.feed, Body: s.editor.Fields().Body}
	s.suggestion.Set("streaming")
	go func() {
		stream, err := grpcws.OpenServerStream(s.ctx, client, shared.MethodSuggest, args,
			shared.JSON[shared.SuggestArgs]{}, shared.JSON[shared.SuggestEvent]{})
		if err != nil {
			s.suggestion.Set("failed")
			return
		}
		defer func() { _ = stream.Close() }()
		preview, candidate, done := "", "", false
		for {
			event, err := stream.Recv()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				s.suggestion.Set("failed")
				return
			}
			if event.Done {
				candidate, done = event.Candidate, true
				continue
			}
			preview += event.Preview
			s.suggestion.Set("streaming: " + preview)
		}
		if !done {
			s.suggestion.Set("failed")
			return
		}
		switch err := s.editor.StageSuggestion(run, revision, draftreview.Fields{Body: candidate}); {
		case errors.Is(err, draftreview.ErrStale):
			s.suggestion.Set("rejected stale suggestion")
		case err != nil:
			s.suggestion.Set("failed")
		default:
			s.suggestion.Set("ready: " + candidate)
		}
	}()
}

func (s *session) apply() {
	if err := s.editor.ApplySuggestion(); err != nil {
		s.suggestion.Set("nothing to apply")
		return
	}
	s.show()
	s.suggestion.Set("applied")
}

func (s *session) undo() {
	s.editor.History().Undo()
	s.show()
	s.reviewed.Set("")
}

func (s *session) review() {
	s.reviewOf = s.editor.ReviewCurrent()
	s.reviewed.Set("reviewing: " + s.reviewOf.Fields.Body)
}

func (s *session) publish() {
	client, review := s.client, s.reviewOf
	if client == nil {
		s.reviewed.Set("offline")
		return
	}
	go func() {
		_, err := s.editor.Publish(s.ctx, review, true, tunnelPublisher{client: client, feed: s.feed})
		if err != nil {
			s.reviewed.Set("publish refused: review the draft again")
			return
		}
		s.editor.Edit(draftreview.Fields{})
		s.show()
		s.reviewed.Set("published")
	}()
}

type tunnelPublisher struct {
	client *grpcws.Client
	feed   string
}

func (p tunnelPublisher) Publish(ctx context.Context, f draftreview.Fields, revision uint64) (uint64, error) {
	id := "ui-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	_, err := grpcws.Unary(ctx, p.client, shared.MethodPublish, shared.PublishArgs{FeedID: p.feed, PostID: id, Body: f.Body},
		shared.JSON[shared.PublishArgs]{}, shared.JSON[shared.FeedEvent]{})
	return revision + 1, err
}

func (tunnelPublisher) Compensate(context.Context, draftreview.Fields, uint64) (uint64, error) {
	return 0, errors.New("compensation is not offered")
}
