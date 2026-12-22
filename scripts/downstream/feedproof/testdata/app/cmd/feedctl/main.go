//go:build !js || !wasm

// Command feedctl is a native gRPC client of the feed service. It reads
// FEED_GRPC (host:port), FEED_CA and FEED_TOKEN.
//
//	feedctl list FEED
//	feedctl publish FEED ID BODY
//	feedctl watch FEED AFTER   (one JSON event per line until interrupted)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"app/shared"
)

type codec struct{}

func (codec) Marshal(v any) ([]byte, error)      { return json.Marshal(v) }
func (codec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
func (codec) Name() string                       { return "proto" }

func main() {
	if err := run(); err != nil {
		fmt.Println("ERROR", status.Code(err), err)
		os.Exit(1)
	}
}

func run() error {
	creds, err := credentials.NewClientTLSFromFile(os.Getenv("FEED_CA"), "")
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(os.Getenv("FEED_GRPC"), grpc.WithTransportCredentials(creds), grpc.WithDefaultCallOptions(grpc.ForceCodec(codec{})))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+os.Getenv("FEED_TOKEN"))
	out := json.NewEncoder(os.Stdout)
	args := os.Args[1:]
	switch args[0] {
	case "list":
		var page shared.FeedPage
		if err := conn.Invoke(ctx, shared.MethodList, shared.FeedArgs{FeedID: args[1]}, &page); err != nil {
			return err
		}
		return out.Encode(page)
	case "publish":
		var event shared.FeedEvent
		if err := conn.Invoke(ctx, shared.MethodPublish, shared.PublishArgs{FeedID: args[1], PostID: args[2], Body: args[3]}, &event); err != nil {
			return err
		}
		return out.Encode(event)
	case "watch":
		after, err := strconv.ParseUint(args[2], 10, 64)
		if err != nil {
			return err
		}
		// The cursor is the only state carried from one connection to the next.
		for ctx.Err() == nil {
			stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, shared.MethodWatch)
			if err == nil {
				err = stream.SendMsg(shared.WatchArgs{FeedID: args[1], After: after})
			}
			if err == nil {
				err = stream.CloseSend()
			}
			for err == nil {
				var event shared.FeedEvent
				if err = stream.RecvMsg(&event); err == nil {
					after = event.Sequence
					err = out.Encode(event)
				}
			}
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "resuming after", after, status.Code(err))
			}
			select {
			case <-ctx.Done():
			case <-time.After(250 * time.Millisecond):
			}
		}
		return nil
	}
	return errors.New("unknown command")
}
