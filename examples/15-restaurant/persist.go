package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

const saveKey = "fw.restaurant.v2"

// ReturningCookie names the cookie a browser carries once it holds saved
// service state. The server uses it to choose between rendering the floor and
// sending the client shell.
const ReturningCookie = "fw_returning"

// A snapshot is the persisted and cross-tab-synchronised service state: the
// sending tab's id, the clock flags, the world and the simulation, written with
// the wire codec. The closed-bill history is not included: it is regenerated
// from its seed.
//
// Conflict rule: whole state, last writer wins. A tab that receives a snapshot
// adopts it, so an order placed in one tab appears on the kitchen display in
// the other within a throttle interval.

type stringCodec struct{}

func (stringCodec) Encode(v string) ([]byte, error) { return []byte(v), nil }
func (stringCodec) Decode(b []byte) (string, error) { return string(b), nil }

// restore loads the saved service and opens the cross-tab channel.
func (s *Store) restore() {
	s.tab = strconv.FormatInt(time.Now().UnixNano(), 36)
	// Effect runs after mount and never on the server, which is where the
	// first visit's hydration is already done.
	rx.Effect(s.ctx, func(context.Context, *rx.Track) { markReturning() })
	saved := storage.LocalSignal(s.ctx, saveKey, "")
	if raw := saved.Peek(); raw != "" {
		s.adopt(raw)
	}
	bus := realtime.OpenTabBus(s.ctx, "fw.restaurant.sync", realtime.Codec[string](stringCodec{}))
	s.broadcast = func(raw string) { _ = bus.Send(raw) }
	bus.Subscribe(func(raw string) {
		if s.adopt(raw) {
			s.syncAll0()
		}
	})
	dirty := false
	save := func() {
		dirty = false
		raw, err := s.encode()
		if err != nil {
			return
		}
		saved.Set(raw)
		s.broadcast(raw)
	}
	throttled := rx.Throttle(s.ctx, 400*time.Millisecond, save)
	s.saveSoon = func() {
		dirty = true
		throttled()
	}
	// A change made in the last throttle window must still survive a reload, so
	// a pending save is flushed when the page is hidden. A tab with nothing
	// pending writes nothing and cannot overwrite another tab's newer state.
	onPageHide(func() {
		if dirty {
			save()
		}
	})
}

// syncAll0 reconciles without scheduling a save, so adopting a snapshot does
// not echo it back to the tab it came from.
func (s *Store) syncAll0() { s.sync() }

func (s *Store) encode() (string, error) {
	var out wire.Writer
	out.Str(s.tab)
	out.Bool(s.Running.Peek())
	out.Int(int64(s.Speed.Peek()))
	out.Bool(s.Rush.Peek())
	s.W.Encode(&out)
	s.Sim.Encode(&out)
	return out.Text(), nil
}

// adopt applies a snapshot from storage or another tab. It reports whether the
// snapshot was usable and came from another tab.
func (s *Store) adopt(raw string) bool {
	in := wire.NewReader(raw)
	tab, running, speed, rush := in.Str(), in.Bool(), int(in.Int()), in.Bool()
	world, err := pos.Decode(in)
	if err != nil || tab == s.tab {
		return false
	}
	sm, err := sim.Decode(in)
	if err != nil {
		return false
	}
	world.Menu = s.Menu
	s.W, s.Sim = world, sm
	if s.Speed != nil {
		s.Speed.Set(max(speed, 1))
		s.Rush.Set(rush)
		// Another tab is playing the service: this one follows it.
		s.Running.Set(false)
		s.Following.Set(running)
	}
	s.History.Clear()
	return true
}
