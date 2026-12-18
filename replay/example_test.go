package replay_test

import (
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
