package idbsync

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// SyncedListOptions configures a one-call IndexedDB-backed, cross-tab synced
// reactive list created by NewSyncedList.
type SyncedListOptions[K comparable, T any] struct {
	// DBName is the IndexedDB database name to open.
	DBName string
	// StoreName is the IndexedDB object store name.
	StoreName string
	// ChannelName is the BroadcastChannel name used for cross-tab fanout.
	// When empty, ChannelName defaults to "fw-synced-list:" + DBName + ":" + StoreName.
	ChannelName string
	// Version optionally specifies the schema version when Migrations is empty.
	// Defaults to 1.
	Version int
	// Key extracts the unique primary key of type K for an item.
	Key func(T) K
	// EncodeKey converts a key of type K into its string representation for
	// IndexedDB storage and cross-tab messaging. Optional for string and
	// standard integer key types.
	EncodeKey func(K) string
	// DecodeKey parses a string key back into type K. Optional for string and
	// standard integer key types.
	DecodeKey func(string) (K, error)
	// Codec encodes and decodes items of type T without reflection (for example,
	// a codec returned by idb.RecordCodec). Optional for built-in scalar types
	// ([]byte, string, int, int64, float64, bool).
	Codec idb.Codec[T]
	// Less optionally defines the display sort order of List().
	Less func(a, b T) bool
	// OnConflict resolves conflicts when an incoming remote record shares a key
	// with an existing local record. Defaults to last-write / remote wins.
	OnConflict func(local, remote T) T
	// ExistingList optionally attaches directly to an existing *rx.KeyedList[K, T]
	// so persistence and cross-tab sync operate in place without copying.
	ExistingList *rx.KeyedList[K, T]
	// Migrations optionally defines explicit IndexedDB schema migrations.
	// When empty, a default migration creating StoreName is generated.
	Migrations []idb.Migration
}

// SyncedList binds an IndexedDB object store, a single-copy *rx.KeyedList[K, T],
// and a BroadcastChannel into one owner-scoped primitive with echo suppression
// and pluggable conflict resolution.
type SyncedList[K comparable, T any] struct {
	ctx        context.Context
	db         *idb.DB
	store      string
	channel    string
	senderID   string
	codec      idb.Codec[T]
	codecs     []idb.Codec[T]
	keyFn      func(T) K
	encodeKey  func(K) string
	decodeKey  func(string) (K, error)
	less       func(a, b T) bool
	onConflict func(local, remote T) T

	queue    *idb.WriteQueue
	col      *idb.KeyedCollection[K, T]
	list     *rx.KeyedList[K, T]
	readySig *rx.Signal[bool]
	errSig   *rx.Signal[error]
	bus      *realtime.BroadcastBus
	clock    *Clock

	mu         sync.Mutex
	versions   map[K]HLC
	tombstones map[K]HLC
	closed     bool
	closeErr   error
	stopAfter  func() bool
}

// NewSyncedList opens DBName, wires a single-copy idb.KeyedCollection over
// ExistingList (or a new rx.KeyedList), loads persisted items from IndexedDB,
// and subscribes to BroadcastChannel updates from sibling tabs.
//
// All owned resources (BroadcastChannel, WriteQueue, KeyedCollection, DB) are
// automatically closed when ctx is canceled or its attached rx.Owner disposes.
func NewSyncedList[K comparable, T any](ctx context.Context, opts SyncedListOptions[K, T]) (*SyncedList[K, T], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.DBName == "" || opts.StoreName == "" || opts.Key == nil {
		return nil, ErrInvalidOptions
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	encodeKey := opts.EncodeKey
	if encodeKey == nil {
		encodeKey = defaultEncodeKey[K]
	}
	decodeKey := opts.DecodeKey
	if decodeKey == nil {
		decodeKey = defaultDecodeKey[K]
	}
	onConflict := opts.OnConflict
	if onConflict == nil {
		onConflict = func(_, remote T) T { return remote }
	}
	channelName := opts.ChannelName
	if channelName == "" {
		channelName = "fw-synced-list:" + opts.DBName + ":" + opts.StoreName
	}

	migrations := opts.Migrations
	if len(migrations) == 0 {
		targetVer := opts.Version
		if targetVer < 1 {
			targetVer = 1
		}
		storeName := opts.StoreName
		migrations = make([]idb.Migration, targetVer)
		migrations[0] = idb.Migration{
			Version: 1,
			Up: func(u *idb.Upgrader) error {
				return u.CreateStore(idb.StoreSchema{Name: storeName})
			},
		}
		for v := 2; v <= targetVer; v++ {
			migrations[v-1] = idb.Migration{
				Version: v,
				Up:      func(_ *idb.Upgrader) error { return nil },
			}
		}
	}

	db, err := idb.Open(ctx, opts.DBName, idb.OpenOpts{
		Migrations: migrations,
	})
	if err != nil {
		return nil, err
	}

	queue := idb.NewWriteQueue(ctx)
	col := idb.NewKeyedCollection[K, T](ctx, db, idb.KeyedCollectionOptions[K, T]{
		Store:        opts.StoreName,
		Codec:        opts.Codec,
		Key:          opts.Key,
		FormatKey:    encodeKey,
		Less:         opts.Less,
		Queue:        queue,
		ExistingList: opts.ExistingList,
	})

	var codecs []idb.Codec[T]
	if opts.Codec != nil {
		codecs = []idb.Codec[T]{opts.Codec}
	}

	senderID := nextPeerID()
	s := &SyncedList[K, T]{
		ctx:        ctx,
		db:         db,
		store:      opts.StoreName,
		channel:    channelName,
		senderID:   senderID,
		codec:      opts.Codec,
		codecs:     codecs,
		keyFn:      opts.Key,
		encodeKey:  encodeKey,
		decodeKey:  decodeKey,
		less:       opts.Less,
		onConflict: onConflict,
		queue:      queue,
		col:        col,
		list:       col.List(),
		readySig:   rx.New(false),
		errSig:     rx.NewEqual[error](nil, func(a, b error) bool { return a == nil && b == nil }),
		clock:      NewClock(senderID),
		versions:   make(map[K]HLC),
		tombstones: make(map[K]HLC),
	}

	if err := col.Load(ctx); err != nil {
		col.Close()
		queue.Close()
		_ = db.Close()
		s.errSig.Set(err)
		return nil, err
	}

	if bus, busErr := realtime.OpenChannel(ctx, channelName); busErr == nil {
		s.bus = bus
		bus.OnMessage(s.onMessage)
	}

	s.readySig.Set(true)

	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(func() {
			_ = s.Close()
		})
	}
	if ctx.Done() != nil {
		s.mu.Lock()
		if !s.closed {
			s.stopAfter = context.AfterFunc(ctx, func() {
				_ = s.Close()
			})
		}
		s.mu.Unlock()
	}

	return s, nil
}

// List returns the live single-copy reactive KeyedList backing this SyncedList.
func (s *SyncedList[K, T]) List() *rx.KeyedList[K, T] {
	if s == nil {
		return nil
	}
	return s.list
}

// Ready returns a reactive signal that turns true once initial IndexedDB load completes.
func (s *SyncedList[K, T]) Ready() *rx.Signal[bool] {
	if s == nil {
		return nil
	}
	return s.readySig
}

// Err returns a reactive signal carrying the last persistence or sync error.
func (s *SyncedList[K, T]) Err() *rx.Signal[error] {
	if s == nil {
		return nil
	}
	return s.errSig
}

// Put optimistically upserts item into List(), persists it to IndexedDB, and
// broadcasts the update to sibling tabs on success.
func (s *SyncedList[K, T]) Put(ctx context.Context, item T) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if ctx == nil {
		ctx = s.ctx
	}
	raw, err := encodeSyncedItem(item, s.codec)
	if err != nil {
		s.errSig.Set(err)
		return err
	}
	done := make(chan error, 1)
	s.col.Put(item, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalPut(s.keyFn(item))
	s.errSig.Set(nil)
	s.post(encodeFields("SL2:put", s.senderID, ts.String(), string(raw)))
	return nil
}

// PutMany optimistically upserts items in one reactive publish and one
// IndexedDB transaction, broadcasting the batch to sibling tabs on success.
func (s *SyncedList[K, T]) PutMany(ctx context.Context, items []T) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = s.ctx
	}
	encoded := make([]string, 0, len(items))
	for _, item := range items {
		raw, err := encodeSyncedItem(item, s.codec)
		if err != nil {
			s.errSig.Set(err)
			return err
		}
		encoded = append(encoded, string(raw))
	}
	done := make(chan error, 1)
	s.col.PutMany(items, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalPutMany(items)
	fields := make([]string, 3, 3+len(encoded))
	fields[0] = "SL2:putm"
	fields[1] = s.senderID
	fields[2] = ts.String()
	fields = append(fields, encoded...)
	s.errSig.Set(nil)
	s.post(encodeFields(fields...))
	return nil
}

// Delete optimistically removes key from List(), deletes it from IndexedDB, and
// broadcasts the deletion to sibling tabs on success.
func (s *SyncedList[K, T]) Delete(ctx context.Context, key K) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if ctx == nil {
		ctx = s.ctx
	}
	done := make(chan error, 1)
	s.col.Delete(key, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalDelete(key)
	s.errSig.Set(nil)
	s.post(encodeFields("SL2:del", s.senderID, ts.String(), s.encodeKey(key)))
	return nil
}

// DeleteMany optimistically removes keys from List(), deletes them in a single
// IndexedDB transaction, and broadcasts the batch deletion to sibling tabs on success.
func (s *SyncedList[K, T]) DeleteMany(ctx context.Context, keys []K) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = s.ctx
	}
	done := make(chan error, 1)
	s.col.DeleteMany(keys, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalDeleteMany(keys)
	fields := make([]string, 3, 3+len(keys))
	fields[0] = "SL2:delm"
	fields[1] = s.senderID
	fields[2] = ts.String()
	for _, k := range keys {
		fields = append(fields, s.encodeKey(k))
	}
	s.errSig.Set(nil)
	s.post(encodeFields(fields...))
	return nil
}

// Replace atomically replaces the entire list in one reactive publish and one
// IndexedDB transaction, broadcasting the replacement to sibling tabs on success.
func (s *SyncedList[K, T]) Replace(ctx context.Context, items []T) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if ctx == nil {
		ctx = s.ctx
	}
	encoded := make([]string, 0, len(items))
	for _, item := range items {
		raw, err := encodeSyncedItem(item, s.codec)
		if err != nil {
			s.errSig.Set(err)
			return err
		}
		encoded = append(encoded, string(raw))
	}
	prevItems := s.list.PeekAll()
	done := make(chan error, 1)
	s.col.Replace(items, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalReplace(prevItems, items)
	fields := make([]string, 3, 3+len(encoded))
	fields[0] = "SL2:repl"
	fields[1] = s.senderID
	fields[2] = ts.String()
	fields = append(fields, encoded...)
	s.errSig.Set(nil)
	s.post(encodeFields(fields...))
	return nil
}

// Close releases the BroadcastChannel, KeyedCollection, WriteQueue, and DB
// owned by this SyncedList. Close is idempotent.
func (s *SyncedList[K, T]) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return err
	}
	s.closed = true
	stopAfter := s.stopAfter
	s.stopAfter = nil
	bus := s.bus
	s.bus = nil
	col := s.col
	queue := s.queue
	db := s.db
	clear(s.versions)
	clear(s.tombstones)
	s.mu.Unlock()

	if stopAfter != nil {
		stopAfter()
	}
	var errs []error
	if bus != nil {
		if err := bus.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if col != nil {
		col.Close()
	}
	if queue != nil {
		queue.Close()
	}
	if db != nil {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	err := errors.Join(errs...)
	s.mu.Lock()
	s.closeErr = err
	s.mu.Unlock()
	return err
}

func (s *SyncedList[K, T]) checkOpen(ctx context.Context) error {
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func (s *SyncedList[K, T]) post(payload []byte) {
	s.mu.Lock()
	closed := s.closed
	bus := s.bus
	s.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post(payload)
}

// compareHLCCausal compares the causal (WallMs, Logical) components of two HLCs
// without the NodeID tie-breaker so delete-vs-put ties break deterministically in
// favor of delete across all peers regardless of senderID ordering.
func compareHLCCausal(a, b HLC) int {
	if a.WallMs < b.WallMs {
		return -1
	}
	if a.WallMs > b.WallMs {
		return 1
	}
	if a.Logical < b.Logical {
		return -1
	}
	if a.Logical > b.Logical {
		return 1
	}
	return 0
}

func (s *SyncedList[K, T]) recordLocalPut(key K) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	s.versions[key] = ts
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalPutMany(items []T) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	for _, item := range items {
		s.versions[s.keyFn(item)] = ts
	}
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalDelete(key K) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	s.tombstones[key] = ts
	delete(s.versions, key)
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalDeleteMany(keys []K) HLC {
	ts := s.clock.Now()
	s.mu.Lock()
	for _, k := range keys {
		s.tombstones[k] = ts
		delete(s.versions, k)
	}
	s.mu.Unlock()
	return ts
}

func (s *SyncedList[K, T]) recordLocalReplace(prevItems, nextItems []T) HLC {
	ts := s.clock.Now()
	nextKeys := make(map[K]struct{}, len(nextItems))
	for _, item := range nextItems {
		nextKeys[s.keyFn(item)] = struct{}{}
	}
	s.mu.Lock()
	for _, item := range prevItems {
		k := s.keyFn(item)
		if _, keep := nextKeys[k]; !keep {
			s.tombstones[k] = ts
			delete(s.versions, k)
		}
	}
	for k := range s.versions {
		if _, keep := nextKeys[k]; !keep {
			s.tombstones[k] = ts
			delete(s.versions, k)
		}
	}
	for k := range nextKeys {
		s.versions[k] = ts
	}
	s.mu.Unlock()
	return ts
}

// Wire protocol:
//   - Legacy v1: "SL:<op>", senderID, payloads... (accepted for backwards compatibility)
//   - Tombstone-aware v2: "SL2:<op>", senderID, hlcString, payloads... (emitted by SyncedList)
func (s *SyncedList[K, T]) onMessage(data []byte) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	fields, ok := decodeFields(data)
	if !ok || len(fields) < 2 {
		return
	}
	// Suppress self-originated echoes even on transports that echo to sender.
	if fields[1] == s.senderID {
		return
	}

	op := fields[0]
	var (
		ts         HLC
		hasTS      bool
		payloadIdx = 2
	)
	switch op {
	case "SL2:put", "SL2:putm", "SL2:del", "SL2:delm", "SL2:repl":
		if len(fields) < 3 {
			return
		}
		parsed, ok := ParseHLC(fields[2])
		if !ok {
			return
		}
		ts = parsed
		hasTS = true
		payloadIdx = 3
		s.clock.Receive(ts)
	}

	switch op {
	case "SL:put", "SL2:put":
		if len(fields) <= payloadIdx {
			return
		}
		item, err := decodeSyncedItem(s.codec, []byte(fields[payloadIdx]))
		if err != nil {
			s.errSig.Set(err)
			return
		}
		s.applyRemotePut(item, ts, hasTS)
	case "SL:putm", "SL2:putm":
		items := make([]T, 0, len(fields)-payloadIdx)
		for _, raw := range fields[payloadIdx:] {
			item, err := decodeSyncedItem(s.codec, []byte(raw))
			if err != nil {
				s.errSig.Set(err)
				return
			}
			items = append(items, item)
		}
		s.applyRemotePutMany(items, ts, hasTS)
	case "SL:del", "SL2:del":
		if len(fields) <= payloadIdx {
			return
		}
		key, err := s.decodeKey(fields[payloadIdx])
		if err != nil {
			s.errSig.Set(err)
			return
		}
		s.applyRemoteDelete(key, ts, hasTS)
	case "SL:delm", "SL2:delm":
		keys := make([]K, 0, len(fields)-payloadIdx)
		for _, raw := range fields[payloadIdx:] {
			key, err := s.decodeKey(raw)
			if err != nil {
				s.errSig.Set(err)
				return
			}
			keys = append(keys, key)
		}
		s.applyRemoteDeleteMany(keys, ts, hasTS)
	case "SL:repl", "SL2:repl":
		items := make([]T, 0, len(fields)-payloadIdx)
		for _, raw := range fields[payloadIdx:] {
			item, err := decodeSyncedItem(s.codec, []byte(raw))
			if err != nil {
				s.errSig.Set(err)
				return
			}
			items = append(items, item)
		}
		s.applyRemoteReplace(items, ts, hasTS)
	}
}

func (s *SyncedList[K, T]) allowRemotePutLocked(key K, ts HLC, hasTS bool) bool {
	if tomb, hasTomb := s.tombstones[key]; hasTomb {
		if !hasTS || compareHLCCausal(ts, tomb) <= 0 {
			return false
		}
	}
	if hasTS {
		if cur, hasVer := s.versions[key]; !hasVer || ts.After(cur) {
			s.versions[key] = ts
		}
	}
	return true
}

func (s *SyncedList[K, T]) allowRemoteDeleteLocked(key K, ts HLC, hasTS bool) bool {
	effectiveTS := ts
	if !hasTS {
		effectiveTS = s.clock.Now()
	}
	if prev, hasTomb := s.tombstones[key]; !hasTomb || effectiveTS.After(prev) {
		s.tombstones[key] = effectiveTS
	}
	if hasTS {
		if ver, hasVer := s.versions[key]; hasVer && compareHLCCausal(ts, ver) < 0 {
			return false
		}
	}
	delete(s.versions, key)
	return true
}

func (s *SyncedList[K, T]) applyRemotePut(remote T, ts HLC, hasTS bool) {
	key := s.keyFn(remote)
	s.mu.Lock()
	allow := s.allowRemotePutLocked(key, ts, hasTS)
	s.mu.Unlock()
	if !allow {
		return
	}

	resolved := remote
	if local, exists := s.list.PeekKey(key); exists {
		resolved = s.onConflict(local, remote)
	}
	s.upsertLocalList(key, resolved)
	storeKey := s.encodeKey(key)
	s.queue.Enqueue(func(qctx context.Context) error {
		return idb.Put[T](qctx, s.db, s.store, storeKey, resolved, s.codecs...)
	})
}

func (s *SyncedList[K, T]) applyRemotePutMany(remotes []T, ts HLC, hasTS bool) {
	if len(remotes) == 0 {
		return
	}
	allowed := make([]T, 0, len(remotes))
	s.mu.Lock()
	for _, remote := range remotes {
		if s.allowRemotePutLocked(s.keyFn(remote), ts, hasTS) {
			allowed = append(allowed, remote)
		}
	}
	s.mu.Unlock()
	if len(allowed) == 0 {
		return
	}

	resolved := make([]T, len(allowed))
	for i, remote := range allowed {
		key := s.keyFn(remote)
		if local, exists := s.list.PeekKey(key); exists {
			resolved[i] = s.onConflict(local, remote)
		} else {
			resolved[i] = remote
		}
	}
	s.upsertManyLocalList(resolved)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, item := range resolved {
				f := idb.TxPut[T](tx, s.store, s.encodeKey(s.keyFn(item)), item, s.codecs...)
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}

func (s *SyncedList[K, T]) applyRemoteDelete(key K, ts HLC, hasTS bool) {
	s.mu.Lock()
	allow := s.allowRemoteDeleteLocked(key, ts, hasTS)
	s.mu.Unlock()
	if !allow {
		return
	}

	s.list.RemoveKey(key)
	storeKey := s.encodeKey(key)
	s.queue.Enqueue(func(qctx context.Context) error {
		return idb.Delete(qctx, s.db, s.store, storeKey)
	})
}

func (s *SyncedList[K, T]) applyRemoteDeleteMany(keys []K, ts HLC, hasTS bool) {
	if len(keys) == 0 {
		return
	}
	effectiveKeys := make([]K, 0, len(keys))
	s.mu.Lock()
	for _, k := range keys {
		if s.allowRemoteDeleteLocked(k, ts, hasTS) {
			effectiveKeys = append(effectiveKeys, k)
		}
	}
	s.mu.Unlock()
	if len(effectiveKeys) == 0 {
		return
	}

	removeSet := make(map[K]struct{}, len(effectiveKeys))
	for _, k := range effectiveKeys {
		removeSet[k] = struct{}{}
	}
	current := s.list.PeekAll()
	next := make([]T, 0, len(current))
	for _, item := range current {
		if _, drop := removeSet[s.keyFn(item)]; !drop {
			next = append(next, item)
		}
	}
	s.list.SetAll(next)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, k := range effectiveKeys {
				f := idb.TxDelete(tx, s.store, s.encodeKey(k))
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}

func (s *SyncedList[K, T]) applyRemoteReplace(remotes []T, ts HLC, hasTS bool) {
	current := s.list.PeekAll()
	nextKeys := make(map[K]struct{}, len(remotes))
	allowedRemotes := make([]T, 0, len(remotes))
	var removedKeys []K
	keptLocal := make([]T, 0)

	s.mu.Lock()
	for _, remote := range remotes {
		key := s.keyFn(remote)
		nextKeys[key] = struct{}{}
		if s.allowRemotePutLocked(key, ts, hasTS) {
			allowedRemotes = append(allowedRemotes, remote)
		}
	}
	for _, item := range current {
		k := s.keyFn(item)
		if _, inRemote := nextKeys[k]; !inRemote {
			if s.allowRemoteDeleteLocked(k, ts, hasTS) {
				removedKeys = append(removedKeys, k)
			} else {
				keptLocal = append(keptLocal, item)
			}
		}
	}
	s.mu.Unlock()

	resolvedRemotes := make([]T, 0, len(allowedRemotes))
	for _, remote := range allowedRemotes {
		key := s.keyFn(remote)
		if local, exists := s.list.PeekKey(key); exists {
			resolvedRemotes = append(resolvedRemotes, s.onConflict(local, remote))
		} else {
			resolvedRemotes = append(resolvedRemotes, remote)
		}
	}
	resolved := make([]T, 0, len(resolvedRemotes)+len(keptLocal))
	resolved = append(resolved, resolvedRemotes...)
	resolved = append(resolved, keptLocal...)

	s.sortItems(resolved)
	s.list.SetAll(resolved)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, k := range removedKeys {
				f := idb.TxDelete(tx, s.store, s.encodeKey(k))
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			for _, item := range resolvedRemotes {
				f := idb.TxPut[T](tx, s.store, s.encodeKey(s.keyFn(item)), item, s.codecs...)
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}

func (s *SyncedList[K, T]) upsertLocalList(key K, item T) {
	if s.less == nil {
		if !s.list.UpdateKey(key, func(cur *T) { *cur = item }) {
			s.list.Append(item)
		}
		return
	}
	items := s.list.PeekAll()
	replaced := false
	for i := range items {
		if s.keyFn(items[i]) == key {
			items[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, item)
	}
	s.sortItems(items)
	s.list.SetAll(items)
}

func (s *SyncedList[K, T]) upsertManyLocalList(updates []T) {
	items := s.list.PeekAll()
	idxByKey := make(map[K]int, len(items)+len(updates))
	for i := range items {
		idxByKey[s.keyFn(items[i])] = i
	}
	for _, u := range updates {
		k := s.keyFn(u)
		if idx, exists := idxByKey[k]; exists {
			items[idx] = u
		} else {
			idxByKey[k] = len(items)
			items = append(items, u)
		}
	}
	s.sortItems(items)
	s.list.SetAll(items)
}

func (s *SyncedList[K, T]) sortItems(items []T) {
	if s.less == nil || len(items) < 2 {
		return
	}
	less := s.less
	slices.SortStableFunc(items, func(a, b T) int {
		if less(a, b) {
			return -1
		}
		if less(b, a) {
			return 1
		}
		return 0
	})
}

func waitOp(ctx context.Context, done <-chan error) error {
	if ctx.Done() == nil {
		return <-done
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func putUint64LE(b []byte, v uint64) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
	b[4] = byte(v >> 32)
	b[5] = byte(v >> 40)
	b[6] = byte(v >> 48)
	b[7] = byte(v >> 56)
}

func uint64LE(b []byte) uint64 {
	return uint64(b[0]) |
		uint64(b[1])<<8 |
		uint64(b[2])<<16 |
		uint64(b[3])<<24 |
		uint64(b[4])<<32 |
		uint64(b[5])<<40 |
		uint64(b[6])<<48 |
		uint64(b[7])<<56
}

func encodeSyncedItem[T any](v T, codec idb.Codec[T]) ([]byte, error) {
	if codec != nil {
		return codec.Encode(v)
	}
	switch x := any(v).(type) {
	case []byte:
		cp := make([]byte, len(x))
		copy(cp, x)
		return cp, nil
	case string:
		return []byte(x), nil
	case int:
		var buf [8]byte
		putUint64LE(buf[:], uint64(int64(x)))
		return buf[:], nil
	case int64:
		var buf [8]byte
		putUint64LE(buf[:], uint64(x))
		return buf[:], nil
	case float64:
		var buf [8]byte
		putUint64LE(buf[:], math.Float64bits(x))
		return buf[:], nil
	case bool:
		if x {
			return []byte{1}, nil
		}
		return []byte{0}, nil
	default:
		return nil, idb.ErrNoCodec
	}
}

func decodeSyncedItem[T any](codec idb.Codec[T], data []byte) (T, error) {
	if codec != nil {
		return codec.Decode(data)
	}
	var zero T
	switch any(zero).(type) {
	case []byte:
		cp := make([]byte, len(data))
		copy(cp, data)
		return any(cp).(T), nil
	case string:
		return any(string(data)).(T), nil
	case int:
		if len(data) != 8 {
			return zero, idb.ErrCodec
		}
		return any(int(int64(uint64LE(data)))).(T), nil
	case int64:
		if len(data) != 8 {
			return zero, idb.ErrCodec
		}
		return any(int64(uint64LE(data))).(T), nil
	case float64:
		if len(data) != 8 {
			return zero, idb.ErrCodec
		}
		return any(math.Float64frombits(uint64LE(data))).(T), nil
	case bool:
		if len(data) != 1 || (data[0] != 0 && data[0] != 1) {
			return zero, idb.ErrCodec
		}
		return any(data[0] == 1).(T), nil
	default:
		return zero, idb.ErrNoCodec
	}
}

func defaultEncodeKey[K comparable](k K) string {
	switch v := any(k).(type) {
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uintptr:
		return strconv.FormatUint(uint64(v), 10)
	default:
		return ""
	}
}

func defaultDecodeKey[K comparable](s string) (K, error) {
	var zero K
	switch any(zero).(type) {
	case string:
		return any(s).(K), nil
	case int:
		v, err := strconv.Atoi(s)
		return any(v).(K), err
	case int64:
		v, err := strconv.ParseInt(s, 10, 64)
		return any(v).(K), err
	case int32:
		v, err := strconv.ParseInt(s, 10, 32)
		return any(int32(v)).(K), err
	case int16:
		v, err := strconv.ParseInt(s, 10, 16)
		return any(int16(v)).(K), err
	case int8:
		v, err := strconv.ParseInt(s, 10, 8)
		return any(int8(v)).(K), err
	case uint:
		v, err := strconv.ParseUint(s, 10, 64)
		return any(uint(v)).(K), err
	case uint64:
		v, err := strconv.ParseUint(s, 10, 64)
		return any(v).(K), err
	case uint32:
		v, err := strconv.ParseUint(s, 10, 32)
		return any(uint32(v)).(K), err
	case uint16:
		v, err := strconv.ParseUint(s, 10, 16)
		return any(uint16(v)).(K), err
	case uint8:
		v, err := strconv.ParseUint(s, 10, 8)
		return any(uint8(v)).(K), err
	case uintptr:
		v, err := strconv.ParseUint(s, 10, 64)
		return any(uintptr(v)).(K), err
	default:
		return zero, ErrInvalidOptions
	}
}
