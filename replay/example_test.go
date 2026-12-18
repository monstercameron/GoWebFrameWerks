package replay_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/replay"
)

func ExampleNewRecorder() {
	tick := int64(0)
	rec := replay.NewRecorder("/checkout",
		replay.WithLocale("en-US"),
		replay.WithClock(func() int64 {
			cur := tick
			tick += 10
			return cur
		}),
	)

	rec.RecordInput("label:Email", "ada@example.com")
	rec.RecordClick("role:button:Submit")
	rec.RecordTimerAdvance(250)

	raw, err := replay.EncodeJSON(rec.Snapshot())
	if err != nil {
		panic(err)
	}
	sess, err := replay.DecodeJSON(raw)
	if err != nil {
		panic(err)
	}

	fmt.Printf("v%d %s steps=%d first=%s\n", sess.FormatVersion, sess.InitialURL, len(sess.Steps), sess.Steps[0].Kind)
	// Output:
	// v1 /checkout steps=3 first=input
}

func ExampleNewFlightRecorder() {
	fr := replay.NewFlightRecorder(context.Background(), replay.FlightOptions{
		MaxSteps: 8,
		URL:      "/login?token=secret123",
	})

	fr.Record(replay.Step{Kind: replay.EventInput, Selector: "#email", Value: "ada@example.com"})
	fr.Record(replay.Step{Kind: replay.EventInput, Selector: "#password", Value: "hunter2"})
	fr.Record(replay.Step{Kind: replay.EventClick, Selector: "role:button:SignIn"})

	sess := fr.Snapshot(errors.New("auth failed for ada@example.com"))
	fmt.Println(fr.Len(), sess.InitialURL, sess.Steps[0].Value, sess.Steps[1].Value, sess.ExpectedError)
	// Output:
	// 3 /login?token=[REDACTED] [REDACTED] [REDACTED] auth failed for [REDACTED]
}

func ExampleRedactString() {
	scrubbed := replay.RedactString("Bearer sk_live_secret123 for ada@example.com", replay.DefaultRedactPolicy())
	fmt.Println(scrubbed)
	// Output:
	// [REDACTED] for [REDACTED]
}
