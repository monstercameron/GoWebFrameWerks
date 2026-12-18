//go:build !js || !wasm

package realtime_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

type tabNotice struct {
	Kind string
	Seq  int
}

type tabNoticeCodec struct{}

func (tabNoticeCodec) Encode(n tabNotice) ([]byte, error) {
	return []byte(n.Kind + ":" + strconv.Itoa(n.Seq)), nil
}

func (tabNoticeCodec) Decode(raw []byte) (tabNotice, error) {
	kind, seqStr, ok := strings.Cut(string(raw), ":")
	if !ok {
		return tabNotice{}, errors.New("invalid notice frame")
	}
	seq, err := strconv.Atoi(seqStr)
	if err != nil {
		return tabNotice{}, err
	}
	return tabNotice{Kind: kind, Seq: seq}, nil
}

func ExampleOpenTabBus() {
	hub := realtime.NewBroadcastHub()
	ctxA := realtime.WithBroadcastHub(context.Background(), hub)
	ctxB := realtime.WithBroadcastHub(context.Background(), hub)

	tabA := realtime.OpenTabBus[tabNotice](ctxA, "app-sync", tabNoticeCodec{})
	tabB := realtime.OpenTabBus[tabNotice](ctxB, "app-sync", tabNoticeCodec{})
	defer tabA.Close()
	defer tabB.Close()

	selfEcho := false
	tabA.Subscribe(func(_ tabNotice) {
		selfEcho = true
	})

	var received tabNotice
	tabB.Subscribe(func(msg tabNotice) {
		received = msg
	})

	if err := tabA.Send(tabNotice{Kind: "refresh", Seq: 3}); err != nil {
		panic(err)
	}

	fmt.Printf("transport=%s received=%s:%d selfEcho=%v\n",
		tabA.Transport(), received.Kind, received.Seq, selfEcho)
	// Output:
	// transport=broadcast-channel received=refresh:3 selfEcho=false
}

func ExampleOpenTypedChannel() {
	hub := realtime.NewBroadcastHub()
	base := realtime.WithBroadcastHub(context.Background(), hub)
	ctx, owner := rx.NewRootContext(base)
	defer owner.Dispose()

	encode := func(s string) ([]byte, error) { return []byte(s), nil }
	decode := func(b []byte) (string, error) { return string(b), nil }

	peerA, err := realtime.OpenTypedChannel(ctx, "notifications", encode, decode)
	if err != nil {
		panic(err)
	}
	peerB, err := realtime.OpenTypedChannel(ctx, "notifications", encode, decode)
	if err != nil {
		panic(err)
	}

	var got string
	peerB.OnMessage(func(msg string) {
		got = msg
	})

	if err := peerA.Post("cache-invalidated"); err != nil {
		panic(err)
	}

	fmt.Println(got)
	// Output:
	// cache-invalidated
}
