package idbsync

import (
	"context"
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
