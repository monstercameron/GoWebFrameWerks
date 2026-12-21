package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

// ListDelta describes an incremental or full-reset mutation to a keyed reactive
// list, suitable for streaming over rpc.StreamDef[In, ListDelta[K, T]].
type ListDelta[K comparable, T any] struct {
	// Upsert inserts new items or updates existing items matching the same key.
	Upsert []T `json:"upsert,omitempty"`
	// Delete removes items with the specified keys.
	Delete []K `json:"delete,omitempty"`
	// Reset, when non-nil, replaces the entire list contents before applying
	// any Delete or Upsert entries. A non-nil empty slice resets the list to empty.
	Reset []T `json:"reset"`
	// Cursor is an optional opaque stream cursor/token for resumption or tracking.
	Cursor string `json:"cursor,omitempty"`
}

type callConfig struct {
	onErr     func(error)
	onCursor  func(string)
	cursorSig *rx.Signal[string]
	keyFnAny  any
}

// CallOption configures live RPC sync helpers such as SyncStreamList.
type CallOption interface {
	callOption(*callConfig)
}

type callOptFn func(*callConfig)

func (f callOptFn) callOption(c *callConfig) { f(c) }

// WithOnError registers an error callback invoked when a synced RPC stream
// encounters a transport or decode error.
func WithOnError(fn func(error)) CallOption {
	return callOptFn(func(c *callConfig) {
		c.onErr = fn
	})
}

// WithOnCursor registers a callback invoked whenever a received ListDelta carries
// a non-empty Cursor.
func WithOnCursor(fn func(string)) CallOption {
	return callOptFn(func(c *callConfig) {
		c.onCursor = fn
	})
}

// WithCursorSignal binds sig so it is updated whenever a received ListDelta
// carries a non-empty Cursor.
func WithCursorSignal(sig *rx.Signal[string]) CallOption {
	return callOptFn(func(c *callConfig) {
		c.cursorSig = sig
	})
}

// WithStreamKeyFunc provides an explicit O(1) key extractor for ListDelta.Upsert
// items. When omitted, SyncList/SyncStreamList automatically check for a Key() K
// method or fall back to KeyedList's internal key function.
func WithStreamKeyFunc[K comparable, T any](fn func(T) K) CallOption {
	return callOptFn(func(c *callConfig) {
		c.keyFnAny = fn
	})
}

// ApplyListDelta applies a single ListDelta directly to list: Reset (when non-nil),
// followed by Delete, followed by Upsert.
func ApplyListDelta[K comparable, T any](list *rx.KeyedList[K, T], delta ListDelta[K, T]) {
	ApplyListDeltaWithKey(list, delta, nil)
}

// ApplyListDeltaWithKey applies delta to list using an optional O(1) keyFn for upserts.
func ApplyListDeltaWithKey[K comparable, T any](list *rx.KeyedList[K, T], delta ListDelta[K, T], keyFn func(T) K) {
	if list == nil {
		return
	}
	if delta.Reset != nil {
		list.SetAll(delta.Reset)
	}
	for _, k := range delta.Delete {
		list.RemoveKey(k)
	}
	for _, item := range delta.Upsert {
		upsertKeyedListItem(list, item, keyFn)
	}
}

func applyListDeltaBatched[K comparable, T any](ctx context.Context, list *rx.KeyedList[K, T], delta ListDelta[K, T], keyFn func(T) K) {
	if rt, ok := rx.RuntimeFromContext(ctx); ok && rt != nil {
		rt.Batch(func() {
			ApplyListDeltaWithKey(list, delta, keyFn)
		})
		return
	}
	ApplyListDeltaWithKey(list, delta, keyFn)
}

func upsertKeyedListItem[K comparable, T any](list *rx.KeyedList[K, T], item T, keyFn func(T) K) {
	if keyFn != nil {
		k := keyFn(item)
		if !list.UpdateKey(k, func(dst *T) { *dst = item }) {
			list.Append(item)
		}
		return
	}
	if keyer, ok := any(item).(interface{ Key() K }); ok {
		k := keyer.Key()
		if !list.UpdateKey(k, func(dst *T) { *dst = item }) {
			list.Append(item)
		}
		return
	}

	// Fast path for new keys: Append succeeds without modifying existing rows.
	if tryAppendUnique(list, item) {
		return
	}
	// Existing key path: locate the matching row via KeyedList.Set, which updates
	// in place when r.key == newKey and refuses to mutate any other row when newKey
	// already exists in the list.
	n := list.PeekLen()
	for i := 0; i < n; i++ {
		if trySetExistingRow(list, i, item) {
			return
		}
	}
}

func tryAppendUnique[K comparable, T any](list *rx.KeyedList[K, T], item T) (appended bool) {
	before := list.PeekLen()
	defer func() {
		if r := recover(); r != nil {
			if err, ok := r.(error); ok {
				if code, ok := errcode.CodeOf(err); ok && code == errcode.RXDupKey {
					appended = false
					return
				}
			}
			panic(r)
		}
	}()
	list.Append(item)
	return list.PeekLen() > before
}

func trySetExistingRow[K comparable, T any](list *rx.KeyedList[K, T], idx int, item T) (updated bool) {
	defer func() {
		if r := recover(); r != nil {
			if err, ok := r.(error); ok {
				if code, ok := errcode.CodeOf(err); ok && code == errcode.RXDupKey {
					updated = false
					return
				}
			}
			panic(r)
		}
	}()
	return list.SetAt(idx, item)
}

// SyncList consumes ListDelta messages from deltas and applies them live into list
// until stop is called, ctx is cancelled, the *rx.Owner on ctx is disposed, or
// deltas is closed.
func SyncList[K comparable, T any](ctx context.Context, list *rx.KeyedList[K, T], deltas <-chan ListDelta[K, T]) (stop func()) {
	if list == nil || deltas == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed()) {
		return func() {}
	}

	subCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(ctx))
	var once sync.Once
	stop = func() {
		once.Do(cancel)
	}
	if hasOwner && owner != nil {
		owner.OnCleanup(stop)
	}

	go func() {
		defer stop()
		for {
			select {
			case <-subCtx.Done():
				return
			case delta, ok := <-deltas:
				if !ok {
					return
				}
				applyListDeltaBatched(subCtx, list, delta, nil)
			}
		}
	}()

	return stop
}

// SyncStreamList subscribes to a server-pushed rpc.StreamDef emitting ListDelta[K, T]
// frames and applies every delta live into list. The stream is automatically closed
// when stop is called, ctx is cancelled, or ctx's *rx.Owner is disposed.
func SyncStreamList[In any, K comparable, T any](
	ctx context.Context,
	list *rx.KeyedList[K, T],
	def *StreamDef[In, ListDelta[K, T]],
	input In,
	opts ...CallOption,
) (stop func()) {
	if list == nil || def == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed()) {
		return func() {}
	}

	var cfg callConfig
	for _, opt := range opts {
		if opt != nil {
			opt.callOption(&cfg)
		}
	}
	keyFn, _ := cfg.keyFnAny.(func(T) K)

	subCancel := def.Subscribe(ctx, input, func(delta ListDelta[K, T]) {
		applyListDeltaBatched(ctx, list, delta, keyFn)
		if delta.Cursor != "" {
			if cfg.cursorSig != nil {
				cfg.cursorSig.Set(delta.Cursor)
			}
			if cfg.onCursor != nil {
				cfg.onCursor(delta.Cursor)
			}
		}
	}, cfg.onErr)

	var once sync.Once
	stop = func() {
		once.Do(subCancel)
	}
	if hasOwner && owner != nil {
		owner.OnCleanup(stop)
	}
	return stop
}

// --- Cross-Tab QueryCache Invalidation ---

const crossTabKeySep = "\x00"

type crossTabInvalidationMsg struct {
	SourceID string   `json:"s"`
	Proc     string   `json:"p,omitempty"`
	Keys     []string `json:"k,omitempty"`
	Targets  []string `json:"t,omitempty"`
	Tags     []string `json:"g,omitempty"`
	All      bool     `json:"a,omitempty"`
}

type crossTabBridge struct {
	sourceID string
	cache    *QueryCache
	bus      *realtime.BroadcastBus
	ownedBus bool
}

var (
	crossTabMu       sync.Mutex
	crossTabBridges  = make(map[*QueryCache][]*crossTabBridge)
	crossTabCacheIDs = make(map[*QueryCache]string)
)

// nextCrossTabSourceID returns a random ID. It must differ between tabs, not
// only within one: a receiver drops messages carrying its own ID, and a
// per-process counter would give the first cache of every tab the same one.
func nextCrossTabSourceID() string {
	return "rpc-tab-" + strconv.FormatUint(rand.Uint64(), 36)
}

func getOrAssignCacheSourceIDLocked(cache *QueryCache) string {
	if cache == nil {
		return nextCrossTabSourceID()
	}
	if id, ok := crossTabCacheIDs[cache]; ok {
		return id
	}
	id := nextCrossTabSourceID()
	crossTabCacheIDs[cache] = id
	return id
}

// QueryKey formats a procedure name and encoded input key for use with
// InvalidateAcrossTabs.
func QueryKey(proc, encodedInput string) string {
	if encodedInput == "" {
		return proc
	}
	return proc + crossTabKeySep + encodedInput
}

// EnableCrossTabInvalidation connects cache to a BroadcastChannel so invalidations
// broadcast from another tab automatically evict matching entries in cache and
// trigger local rx.Resource refetches without echo loops.
//
// If bus is supplied (bus[0] != nil), it is used directly and detached on stop;
// otherwise a BroadcastBus is opened via realtime.BusOpenerFromContext(ctx) or
// realtime.OpenChannel(ctx, channelName) and closed on stop.
func EnableCrossTabInvalidation(
	ctx context.Context,
	cache *QueryCache,
	channelName string,
	bus ...*realtime.BroadcastBus,
) (stop func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cache == nil {
		cache, _ = QueryCacheFromContext(ctx)
	}
	if cache == nil {
		return func() {}
	}
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed()) {
		return func() {}
	}

	var (
		activeBus *realtime.BroadcastBus
		ownedBus  bool
		err       error
	)
	if len(bus) > 0 && bus[0] != nil {
		activeBus = bus[0]
	} else if opener, ok := realtime.BusOpenerFromContext(ctx); ok {
		activeBus, err = opener(ctx, channelName)
		ownedBus = true
	} else {
		activeBus, err = realtime.OpenChannel(ctx, channelName)
		ownedBus = true
	}
	if err != nil || activeBus == nil {
		return func() {}
	}

	crossTabMu.Lock()
	sourceID := getOrAssignCacheSourceIDLocked(cache)
	bridge := &crossTabBridge{
		sourceID: sourceID,
		cache:    cache,
		bus:      activeBus,
		ownedBus: ownedBus,
	}
	crossTabBridges[cache] = append(crossTabBridges[cache], bridge)
	crossTabMu.Unlock()

	activeBus.OnMessage(func(raw []byte) {
		var msg crossTabInvalidationMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			return
		}
		// Never echo or re-apply messages originating from this bridge.
		if msg.SourceID == "" || msg.SourceID == bridge.sourceID {
			return
		}
		applyLocalInvalidationMsg(cache, msg)
	})

	var (
		mu        sync.Mutex
		stopped   bool
		stopAfter func() bool
	)

	stop = func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		stopped = true
		sa := stopAfter
		stopAfter = nil
		mu.Unlock()

		if sa != nil {
			sa()
		}

		crossTabMu.Lock()
		list := crossTabBridges[cache]
		for i, item := range list {
			if item == bridge {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(crossTabBridges, cache)
			delete(crossTabCacheIDs, cache)
		} else {
			crossTabBridges[cache] = list
		}
		crossTabMu.Unlock()

		if ownedBus {
			_ = activeBus.Close()
		} else {
			activeBus.OnMessage(nil)
		}
	}

	if hasOwner && owner != nil {
		owner.OnCleanup(stop)
	}
	if ctx.Done() != nil {
		sa := context.AfterFunc(ctx, stop)
		mu.Lock()
		if stopped {
			mu.Unlock()
			sa()
		} else {
			stopAfter = sa
			mu.Unlock()
		}
	}

	return stop
}

// BroadcastInvalidate invalidates proc (or only the specified encoded input keys
// when len(keys) > 0) in c and broadcasts the invalidation to all other tabs
// attached via EnableCrossTabInvalidation without echo loops.
func (c *QueryCache) BroadcastInvalidate(proc string, keys ...string) error {
	if c == nil {
		return nil
	}
	msg := crossTabInvalidationMsg{
		Proc: proc,
		Keys: keys,
		All:  proc == "",
	}
	applyLocalInvalidationMsg(c, msg)

	bridges := snapshotBridges(c)
	var firstErr error
	for _, b := range bridges {
		outMsg := msg
		outMsg.SourceID = b.sourceID
		raw, err := json.Marshal(outMsg)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := b.bus.Post(raw); err != nil && !errors.Is(err, realtime.ErrClosed) {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// InvalidateAcrossTabs invalidates the specified query keys in cache and broadcasts
// the invalidation across tabs via bus (or via any bridges registered on cache via
// EnableCrossTabInvalidation when bus is nil).
//
// Each entry in keys may be a procedure name (invalidating all cached inputs for
// that procedure) or a compound key created with QueryKey(proc, encodedInput).
// When keys is empty, all cached entries in cache are invalidated.
func InvalidateAcrossTabs(ctx context.Context, cache *QueryCache, bus *realtime.BroadcastBus, keys ...string) error {
	if cache == nil && ctx != nil {
		cache, _ = QueryCacheFromContext(ctx)
	}

	msg := crossTabInvalidationMsg{
		Targets: keys,
		All:     len(keys) == 0,
	}
	if cache != nil {
		applyLocalInvalidationMsg(cache, msg)
	}

	if bus != nil {
		msg.SourceID = bridgeSourceIDForBus(cache, bus)
		if msg.SourceID == "" {
			msg.SourceID = nextCrossTabSourceID()
		}
		raw, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		return bus.Post(raw)
	}

	if cache == nil {
		return nil
	}
	bridges := snapshotBridges(cache)
	var firstErr error
	for _, b := range bridges {
		outMsg := msg
		outMsg.SourceID = b.sourceID
		raw, err := json.Marshal(outMsg)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := b.bus.Post(raw); err != nil && !errors.Is(err, realtime.ErrClosed) {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// InvalidateQueryAcrossTabs invalidates q (optionally scoped to keys) in ctx's
// QueryCache and broadcasts the invalidation to all peer tabs connected via
// EnableCrossTabInvalidation.
func InvalidateQueryAcrossTabs[In, Out any](ctx context.Context, q *QueryDef[In, Out], keys ...In) error {
	if q == nil {
		return nil
	}
	cache, ok := QueryCacheFromContext(ctx)
	if !ok || cache == nil {
		return nil
	}
	if len(keys) == 0 {
		return cache.BroadcastInvalidate(q.m.name)
	}
	encoded := make([]string, 0, len(keys))
	for _, k := range keys {
		raw, err := q.m.codec.Marshal(k)
		if err != nil {
			return err
		}
		encoded = append(encoded, string(raw))
	}
	return cache.BroadcastInvalidate(q.m.name, encoded...)
}

func snapshotBridges(cache *QueryCache) []*crossTabBridge {
	crossTabMu.Lock()
	list := crossTabBridges[cache]
	if len(list) == 0 {
		crossTabMu.Unlock()
		return nil
	}
	out := make([]*crossTabBridge, len(list))
	copy(out, list)
	crossTabMu.Unlock()
	return out
}

func bridgeSourceIDForBus(cache *QueryCache, _ *realtime.BroadcastBus) string {
	if cache == nil {
		return ""
	}
	crossTabMu.Lock()
	defer crossTabMu.Unlock()
	return crossTabCacheIDs[cache]
}

func applyLocalInvalidationMsg(cache *QueryCache, msg crossTabInvalidationMsg) {
	if cache == nil {
		return
	}
	if msg.All {
		invalidateAllProcs(cache)
		return
	}
	if msg.Proc != "" {
		if len(msg.Keys) == 0 {
			cache.invalidateAll(msg.Proc)
		} else {
			cache.invalidateKeys(msg.Proc, msg.Keys)
		}
		return
	}
	if len(msg.Tags) > 0 {
		cache.invalidateTagsAndTargetsLocal(msg.Tags, msg.Targets)
		return
	}
	for _, target := range msg.Targets {
		if target == "" {
			continue
		}
		if proc, input, hasSep := strings.Cut(target, crossTabKeySep); hasSep {
			cache.invalidateKeys(proc, []string{input})
		} else {
			cache.invalidateAll(target)
		}
	}
}

func broadcastTagInvalidation(c *QueryCache, tags []string, procs []string) {
	if c == nil || (len(tags) == 0 && len(procs) == 0) {
		return
	}
	bridges := snapshotBridges(c)
	if len(bridges) == 0 {
		return
	}
	msg := crossTabInvalidationMsg{
		Tags:    tags,
		Targets: procs,
	}
	for _, b := range bridges {
		outMsg := msg
		outMsg.SourceID = b.sourceID
		raw, err := json.Marshal(outMsg)
		if err != nil {
			continue
		}
		_ = b.bus.Post(raw)
	}
}

// invalidateAllProcs evicts every cached entry across all procedures and notifies
// all registered invalidation listeners without removing the listeners themselves.
func invalidateAllProcs(cache *QueryCache) {
	cache.mu.Lock()
	clear(cache.entries)
	var allListeners []invalidationListener
	for _, list := range cache.listeners {
		allListeners = append(allListeners, list...)
	}
	cache.mu.Unlock()

	for _, l := range allListeners {
		if l.fn != nil {
			l.fn("")
		}
	}
}
