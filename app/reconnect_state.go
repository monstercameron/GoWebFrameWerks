package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	// ReconnectStateVersion is the wire schema version stored in ReconnectEnvelope.
	ReconnectStateVersion = "1"
	// MaxReconnectStateBytes caps serialized reconnect snapshots at 256 KiB.
	MaxReconnectStateBytes = 256 * 1024
	// DefaultReconnectTTL is used when NewReconnectStore receives ttl <= 0.
	DefaultReconnectTTL = 5 * time.Minute

	reconnectKeyPrefix = "fw:reconnect:"
)

var (
	// ErrReconnectStateTooLarge is returned by Save when the serialized snapshot
	// exceeds MaxReconnectStateBytes.
	ErrReconnectStateTooLarge = errors.New("app: reconnect state exceeds max size")
	// ErrReconnectStorageUnavailable is returned by Save when the underlying
	// storage backend rejects writes or is unavailable (e.g., sandboxed iframe).
	ErrReconnectStorageUnavailable = errors.New("app: reconnect storage unavailable")
)

// ReconnectEnvelope holds versioned, TTL-bounded state that survives a
// reconnect or update reload.
type ReconnectEnvelope struct {
	Version     string
	SavedAtUnix int64
	TTLSec      int64
	Entries     map[string]string
}

type reconnectEntry struct {
	id      uint64
	key     string
	get     func() string
	restore func(string)
	rt      *rx.Runtime
}

// ReconnectStore tracks keyed state getter/restore callbacks and persists them
// to sessionStorage (on js/wasm) or an in-memory map (on native targets) using
// a compact, deterministic length-prefixed encoding with zero reflection or
// encoding/json dependencies.
type ReconnectStore struct {
	namespace  string
	storageKey string
	ttlSec     int64
	now        func() time.Time

	mu      sync.Mutex
	nextID  uint64
	entries map[string]reconnectEntry
}

// NewReconnectStore constructs a ReconnectStore scoped to namespace with the
// given snapshot TTL. Passing ttl <= 0 uses DefaultReconnectTTL.
func NewReconnectStore(namespace string, ttl time.Duration) *ReconnectStore {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	if ttl <= 0 {
		ttl = DefaultReconnectTTL
	}
	ttlSec := int64(ttl / time.Second)
	if ttlSec <= 0 {
		ttlSec = 1
	}
	return &ReconnectStore{
		namespace:  ns,
		storageKey: reconnectKeyPrefix + ns,
		ttlSec:     ttlSec,
		now:        time.Now,
		entries:    make(map[string]reconnectEntry),
	}
}

// Register binds key to optional get and restore callbacks. When ctx carries an
// *rx.Owner, the registration is automatically removed when that owner is
// disposed. Re-registering an existing key replaces the previous entry without
// allowing the old owner's cleanup to remove the newer registration.
func (s *ReconnectStore) Register(ctx context.Context, key string, get func() string, restore func(string)) {
	if s == nil || key == "" || (get == nil && restore == nil) {
		return
	}
	rt, _ := rx.RuntimeFromContext(ctx)

	s.mu.Lock()
	if s.entries == nil {
		s.entries = make(map[string]reconnectEntry)
	}
	s.nextID++
	id := s.nextID
	s.entries[key] = reconnectEntry{
		id:      id,
		key:     key,
		get:     get,
		restore: restore,
		rt:      rt,
	}
	s.mu.Unlock()

	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		rx.OnCleanup(ctx, func() {
			s.mu.Lock()
			if cur, exists := s.entries[key]; exists && cur.id == id {
				delete(s.entries, key)
			}
			s.mu.Unlock()
		})
	}
}

// Save collects values from all registered getters, encodes them into a
// versioned, TTL-stamped length-prefixed envelope, enforces
// MaxReconnectStateBytes, and persists the snapshot.
func (s *ReconnectStore) Save() error {
	if s == nil {
		return nil
	}

	s.mu.Lock()
	snapshot := make([]reconnectEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		if entry.get != nil {
			snapshot = append(snapshot, entry)
		}
	}
	nowFn := s.now
	ttlSec := s.ttlSec
	storageKey := s.storageKey
	s.mu.Unlock()

	entries := make(map[string]string, len(snapshot))
	for _, entry := range snapshot {
		entries[entry.key] = entry.get()
	}

	if nowFn == nil {
		nowFn = time.Now
	}
	env := ReconnectEnvelope{
		Version:     ReconnectStateVersion,
		SavedAtUnix: nowFn().Unix(),
		TTLSec:      ttlSec,
		Entries:     entries,
	}

	encoded := encodeReconnectEnvelope(env)
	if len(encoded) > MaxReconnectStateBytes {
		return ErrReconnectStateTooLarge
	}
	return writeReconnectRaw(storageKey, encoded)
}

// Restore loads the persisted snapshot, validates its version and TTL, invokes
// each matching registered restore callback inside its runtime batch, and
// clears corrupt, wrong-version, or expired snapshots automatically.
func (s *ReconnectStore) Restore() (restoredCount int, ok bool) {
	if s == nil {
		return 0, false
	}

	s.mu.Lock()
	storageKey := s.storageKey
	nowFn := s.now
	s.mu.Unlock()

	raw, found := readReconnectRaw(storageKey)
	if !found || raw == "" {
		return 0, false
	}
	if len(raw) > MaxReconnectStateBytes {
		s.Clear()
		return 0, false
	}

	env, valid := decodeReconnectEnvelope(raw)
	if !valid || env.Version != ReconnectStateVersion || env.SavedAtUnix <= 0 {
		s.Clear()
		return 0, false
	}

	if nowFn == nil {
		nowFn = time.Now
	}
	nowUnix := nowFn().Unix()
	if env.TTLSec > 0 && nowUnix >= env.SavedAtUnix && (nowUnix-env.SavedAtUnix) >= env.TTLSec {
		s.Clear()
		return 0, false
	}

	type restoreTask struct {
		key string
		val string
		fn  func(string)
		rt  *rx.Runtime
	}

	s.mu.Lock()
	keys := make([]string, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var tasks []restoreTask
	for _, k := range keys {
		entry := s.entries[k]
		if entry.restore == nil {
			continue
		}
		if val, exists := env.Entries[k]; exists {
			tasks = append(tasks, restoreTask{
				key: k,
				val: val,
				fn:  entry.restore,
				rt:  entry.rt,
			})
		}
	}
	s.mu.Unlock()

	if len(tasks) == 0 {
		return 0, true
	}

	// Group tasks by *rx.Runtime so every restore sharing a runtime runs inside a single Batch.
	var batchOrder []*rx.Runtime
	groups := make(map[*rx.Runtime][]restoreTask, 1)
	for _, t := range tasks {
		if _, seen := groups[t.rt]; !seen {
			batchOrder = append(batchOrder, t.rt)
		}
		groups[t.rt] = append(groups[t.rt], t)
	}

	for _, rt := range batchOrder {
		group := groups[rt]
		rt.Batch(func() {
			for _, t := range group {
				t.fn(t.val)
				restoredCount++
			}
		})
	}
	return restoredCount, true
}

// Clear deletes any persisted snapshot for this store's namespace.
func (s *ReconnectStore) Clear() {
	if s == nil {
		return
	}
	deleteReconnectRaw(s.storageKey)
}

func writeLenPrefixedToken(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
	b.WriteByte('\n')
}

// encodeReconnectEnvelope serializes env using deterministic length-prefixed
// tokens: version, savedAtUnix, ttlSec, followed by sorted key/value pairs.
func encodeReconnectEnvelope(env ReconnectEnvelope) string {
	var b strings.Builder
	writeLenPrefixedToken(&b, env.Version)
	writeLenPrefixedToken(&b, strconv.FormatInt(env.SavedAtUnix, 10))
	writeLenPrefixedToken(&b, strconv.FormatInt(env.TTLSec, 10))

	if len(env.Entries) == 0 {
		return b.String()
	}
	keys := make([]string, 0, len(env.Entries))
	for k := range env.Entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		writeLenPrefixedToken(&b, k)
		writeLenPrefixedToken(&b, env.Entries[k])
	}
	return b.String()
}

func readLenPrefixedToken(s string, pos int) (token string, next int, ok bool) {
	if pos < 0 || pos >= len(s) {
		return "", 0, false
	}
	colon := strings.IndexByte(s[pos:], ':')
	if colon <= 0 {
		return "", 0, false
	}
	lenStr := s[pos : pos+colon]
	// Reject leading signs or non-digit bytes so lengths are canonical.
	for i := 0; i < len(lenStr); i++ {
		if lenStr[i] < '0' || lenStr[i] > '9' {
			return "", 0, false
		}
	}
	n, err := strconv.Atoi(lenStr)
	if err != nil || n < 0 {
		return "", 0, false
	}
	start := pos + colon + 1
	if n > len(s)-start-1 {
		return "", 0, false
	}
	end := start + n
	if s[end] != '\n' {
		return "", 0, false
	}
	return s[start:end], end + 1, true
}

func decodeReconnectEnvelope(raw string) (ReconnectEnvelope, bool) {
	if raw == "" {
		return ReconnectEnvelope{}, false
	}
	pos := 0
	version, next, ok := readLenPrefixedToken(raw, pos)
	if !ok {
		return ReconnectEnvelope{}, false
	}
	pos = next

	savedStr, next, ok := readLenPrefixedToken(raw, pos)
	if !ok {
		return ReconnectEnvelope{}, false
	}
	savedAt, err := strconv.ParseInt(savedStr, 10, 64)
	if err != nil {
		return ReconnectEnvelope{}, false
	}
	pos = next

	ttlStr, next, ok := readLenPrefixedToken(raw, pos)
	if !ok {
		return ReconnectEnvelope{}, false
	}
	ttlSec, err := strconv.ParseInt(ttlStr, 10, 64)
	if err != nil || ttlSec < 0 {
		return ReconnectEnvelope{}, false
	}
	pos = next

	entries := make(map[string]string)
	for pos < len(raw) {
		k, nextK, ok := readLenPrefixedToken(raw, pos)
		if !ok {
			return ReconnectEnvelope{}, false
		}
		v, nextV, ok := readLenPrefixedToken(raw, nextK)
		if !ok {
			return ReconnectEnvelope{}, false
		}
		entries[k] = v
		pos = nextV
	}

	return ReconnectEnvelope{
		Version:     version,
		SavedAtUnix: savedAt,
		TTLSec:      ttlSec,
		Entries:     entries,
	}, true
}
