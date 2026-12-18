package sync_test

import (
	"fmt"

	idbsync "github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
)

func ExampleNewClock() {
	clock := idbsync.NewClock("device-a")
	t1 := clock.Now()
	t2 := clock.Now()
	fmt.Println(t2.After(t1), t1.NodeID)
	// Output:
	// true device-a
}

func ExampleNewClockWithNow() {
	wallA := int64(1000)
	wallB := int64(1050)

	clockA := idbsync.NewClockWithNow("device-a", func() int64 { return wallA })
	clockB := idbsync.NewClockWithNow("device-b", func() int64 { return wallB })

	localEv := clockA.Now()
	remoteEv := clockB.Now()
	merged := clockA.Receive(remoteEv)

	parsed, ok := idbsync.ParseHLC(merged.String())
	fmt.Println(localEv.String())
	fmt.Println(merged.String())
	fmt.Println(ok, merged.After(remoteEv), parsed == merged)
	// Output:
	// 1000:0:device-a
	// 1050:1:device-a
	// true true true
}

func ExampleFieldMerge() {
	type note struct {
		ID         string
		Title      string
		TitleClock idbsync.HLC
		Done       bool
		DoneClock  idbsync.HLC
	}

	resolve := idbsync.FieldMerge(
		idbsync.MergeFieldWithClock(
			func(n note) string { return n.Title },
			func(n *note, v string) { n.Title = v },
			func(n note) idbsync.HLC { return n.TitleClock },
			func(n *note, c idbsync.HLC) { n.TitleClock = c },
		),
		idbsync.MergeFieldWithClock(
			func(n note) bool { return n.Done },
			func(n *note, v bool) { n.Done = v },
			func(n note) idbsync.HLC { return n.DoneClock },
			func(n *note, c idbsync.HLC) { n.DoneClock = c },
		),
	)

	tBase := idbsync.HLC{WallMs: 1000, Logical: 0, NodeID: "dev-a"}
	tTitle := idbsync.HLC{WallMs: 1100, Logical: 0, NodeID: "dev-a"}
	tDone := idbsync.HLC{WallMs: 1200, Logical: 0, NodeID: "dev-b"}

	local := note{ID: "n1", Title: "Renamed Offline", TitleClock: tTitle, Done: false, DoneClock: tBase}
	remote := note{ID: "n1", Title: "Original", TitleClock: tBase, Done: true, DoneClock: tDone}

	merged := resolve(local, remote)
	fmt.Printf("%s: title=%q done=%v\n", merged.ID, merged.Title, merged.Done)
	// Output:
	// n1: title="Renamed Offline" done=true
}
