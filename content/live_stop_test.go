package content

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// stop waits for the polling goroutine, so a call made on that goroutine must
// not wait for itself. Each case ends polling from somewhere inside a poll.
func TestLiveCollectionStopFromInsideThePoll(t *testing.T) {
	tests := []struct {
		name string
		// inLoad and inWatcher run on the polling goroutine.
		inLoad, inWatcher func(stop func(), pollOwner *rx.Owner)
	}{
		{name: "from a watcher", inWatcher: func(stop func(), _ *rx.Owner) { stop() }},
		{name: "from load", inLoad: func(stop func(), _ *rx.Owner) { stop() }},
		{name: "by a watcher disposing the poll's owner", inWatcher: func(_ func(), o *rx.Owner) { o.Dispose() }},
		{name: "from a watcher while another goroutine is stopping", inWatcher: func(stop func(), _ *rx.Owner) {
			go stop()
			synctest.Wait() // the other call is now blocked waiting for this poll
			stop()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				watchCtx, watchOwner := rx.NewRootContext(context.Background())
				defer watchOwner.Dispose()
				pollCtx, pollOwner := rx.NewRootContext(context.Background())
				c := NewLiveCollection[string](context.Background(), nil)

				var stop func()
				loads := 0
				returned := make(chan struct{})
				assigned := make(chan struct{}) // closed once stop may be read
				rx.WatchSync(watchCtx, func(tr *rx.Track) {
					if len(c.Entries(tr)) == 0 || tc.inWatcher == nil {
						return
					}
					<-assigned
					tc.inWatcher(stop, pollOwner)
					close(returned)
				})
				stop = c.StartPolling(pollCtx, time.Second, func(context.Context) ([]Entry[string], error) {
					loads++
					if tc.inLoad != nil {
						<-assigned
						tc.inLoad(stop, pollOwner)
						close(returned)
					}
					return []Entry[string]{{Slug: "a"}}, nil
				})
				close(assigned)

				select {
				case <-returned:
				case <-time.After(time.Minute):
					t.Fatal("stop did not return inside the poll")
				}
				stop() // from outside: waits for the polling goroutine to end
				time.Sleep(time.Minute)
				if loads != 1 {
					t.Fatalf("got %d loads, want polling to end after 1", loads)
				}
			})
		})
	}
}

// A stop from outside the poll still returns only once polling has ended.
func TestLiveCollectionStopFromOutsideWaitsForThePoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewLiveCollection[string](context.Background(), nil)
		release := make(chan struct{})
		stop := c.StartPolling(context.Background(), time.Second, func(context.Context) ([]Entry[string], error) {
			<-release
			return nil, nil
		})
		time.Sleep(1500 * time.Millisecond)
		returned := make(chan struct{})
		go func() {
			stop()
			close(returned)
		}()
		synctest.Wait()
		select {
		case <-returned:
			t.Fatal("stop returned while load was still running")
		default:
		}
		close(release)
		<-returned
	})
}
