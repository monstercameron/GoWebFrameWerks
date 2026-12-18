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

	mu        sync.Mutex
	closed    bool
	closeErr  error
	stopAfter func() bool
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

	s := &SyncedList[K, T]{
		ctx:        ctx,
		db:         db,
		store:      opts.StoreName,
		channel:    channelName,
		senderID:   nextPeerID(),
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
	s.errSig.Set(nil)
	s.post(encodeFields("SL:put", s.senderID, string(raw)))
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
	fields := make([]string, 2, 2+len(items))
	fields[0] = "SL:putm"
	fields[1] = s.senderID
	for _, item := range items {
		raw, err := encodeSyncedItem(item, s.codec)
		if err != nil {
			s.errSig.Set(err)
			return err
		}
		fields = append(fields, string(raw))
	}
	done := make(chan error, 1)
	s.col.PutMany(items, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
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
	s.errSig.Set(nil)
	s.post(encodeFields("SL:del", s.senderID, s.encodeKey(key)))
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
	fields := make([]string, 2, 2+len(keys))
	fields[0] = "SL:delm"
	fields[1] = s.senderID
	for _, k := range keys {
		fields = append(fields, s.encodeKey(k))
	}
	done := make(chan error, 1)
	s.col.DeleteMany(keys, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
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
	fields := make([]string, 2, 2+len(items))
	fields[0] = "SL:repl"
	fields[1] = s.senderID
	for _, item := range items {
		raw, err := encodeSyncedItem(item, s.codec)
		if err != nil {
			s.errSig.Set(err)
			return err
		}
		fields = append(fields, string(raw))
	}
	done := make(chan error, 1)
	s.col.Replace(items, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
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

	switch fields[0] {
	case "SL:put":
		if len(fields) < 3 {
			return
		}
		item, err := decodeSyncedItem(s.codec, []byte(fields[2]))
		if err != nil {
			s.errSig.Set(err)
			return
		}
		s.applyRemotePut(item)
	case "SL:putm":
		items := make([]T, 0, len(fields)-2)
		for _, raw := range fields[2:] {
			item, err := decodeSyncedItem(s.codec, []byte(raw))
			if err != nil {
				s.errSig.Set(err)
				return
			}
			items = append(items, item)
		}
		s.applyRemotePutMany(items)
	case "SL:del":
		if len(fields) < 3 {
			return
		}
		key, err := s.decodeKey(fields[2])
		if err != nil {
			s.errSig.Set(err)
			return
		}
		s.applyRemoteDelete(key)
	case "SL:delm":
		keys := make([]K, 0, len(fields)-2)
		for _, raw := range fields[2:] {
			key, err := s.decodeKey(raw)
			if err != nil {
				s.errSig.Set(err)
				return
			}
			keys = append(keys, key)
		}
		s.applyRemoteDeleteMany(keys)
	case "SL:repl":
		items := make([]T, 0, len(fields)-2)
		for _, raw := range fields[2:] {
			item, err := decodeSyncedItem(s.codec, []byte(raw))
			if err != nil {
				s.errSig.Set(err)
				return
			}
			items = append(items, item)
		}
		s.applyRemoteReplace(items)
	}
}

func (s *SyncedList[K, T]) applyRemotePut(remote T) {
	key := s.keyFn(remote)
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

func (s *SyncedList[K, T]) applyRemotePutMany(remotes []T) {
	if len(remotes) == 0 {
		return
	}
	resolved := make([]T, len(remotes))
	for i, remote := range remotes {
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

func (s *SyncedList[K, T]) applyRemoteDelete(key K) {
	s.list.RemoveKey(key)
	storeKey := s.encodeKey(key)
	s.queue.Enqueue(func(qctx context.Context) error {
		return idb.Delete(qctx, s.db, s.store, storeKey)
	})
}

func (s *SyncedList[K, T]) applyRemoteDeleteMany(keys []K) {
	if len(keys) == 0 {
		return
	}
	removeSet := make(map[K]struct{}, len(keys))
	for _, k := range keys {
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
			for _, k := range keys {
				f := idb.TxDelete(tx, s.store, s.encodeKey(k))
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			return nil
		})
	})
}

func (s *SyncedList[K, T]) applyRemoteReplace(remotes []T) {
	resolved := make([]T, len(remotes))
	nextKeys := make(map[K]struct{}, len(remotes))
	for i, remote := range remotes {
		key := s.keyFn(remote)
		nextKeys[key] = struct{}{}
		if local, exists := s.list.PeekKey(key); exists {
			resolved[i] = s.onConflict(local, remote)
		} else {
			resolved[i] = remote
		}
	}
	current := s.list.PeekAll()
	var removedKeys []K
	for _, item := range current {
		k := s.keyFn(item)
		if _, keep := nextKeys[k]; !keep {
			removedKeys = append(removedKeys, k)
		}
	}
	s.sortItems(resolved)
	s.list.SetAll(resolved)
	s.queue.Enqueue(func(qctx context.Context) error {
		return s.db.WriteTx(qctx, []string{s.store}, func(tx *idb.Tx) error {
			for _, k := range removedKeys {
				f := idb.TxDelete(tx, s.store, s.encodeKey(k))
				idb.Then(tx, f, func(_ struct{}) error { return nil })
			}
			for _, item := range resolved {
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
