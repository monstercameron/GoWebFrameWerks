// Package pwa provides Progressive Web App primitives including service worker
// registration and update lifecycle, install prompts, reactive online status,
// logout cache cleanup, durable offline mutation queues, and server-side
// manifest/service-worker generation.
package pwa

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/cache"
	"github.com/monstercameron/GoWebFrameWerks/web/crypto"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

var (
	// ErrInvalidURL indicates an empty or invalid service worker URL.
	ErrInvalidURL = errors.New("pwa: service worker URL must not be empty")
	// ErrUnavailable indicates the required browser PWA API is unavailable.
	ErrUnavailable = errors.New("pwa: browser API unavailable")
	// ErrNoInstallPrompt indicates no deferred beforeinstallprompt event is available.
	ErrNoInstallPrompt = errors.New("pwa: install prompt unavailable")
	// ErrNoSendFunc indicates MutationQueueOpts.Send was nil.
	ErrNoSendFunc = errors.New("pwa: MutationQueueOpts.Send is required")
	// ErrNoCodec indicates no StorageCodec was configured for custom type T.
	ErrNoCodec = errors.New("pwa: no codec configured for type")
	// ErrQueuePaused indicates the mutation queue is paused awaiting re-authentication.
	ErrQueuePaused = errors.New("pwa: mutation queue paused (401/403)")
	// ErrInvalidSyncTag indicates an empty background sync tag.
	ErrInvalidSyncTag = errors.New("pwa: sync tag must not be empty")
	// ErrInvalidSyncInterval indicates a non-positive periodic background sync interval.
	ErrInvalidSyncInterval = errors.New("pwa: periodic sync minInterval must be positive")
)

// LaunchParams describes parameters delivered by the Web Launch Handler API
// (window.launchQueue) when an installed PWA handles a launch or file open.
type LaunchParams struct {
	TargetURL string
	FileNames []string
}

// precacheMark is part of the name of every cache that a worker from
// ServiceWorkerJS fills. It follows ServerConfig.CacheName.
const precacheMark = "fw-precache-"

// ClearUserCaches deletes user/API caches on logout while preserving the static
// build caches of service workers, which have "fw-precache-" in their names.
func ClearUserCaches(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	names, err := cache.CacheNames(ctx)
	if err != nil {
		return err
	}
	for _, name := range names {
		if strings.Contains(name, precacheMark) {
			continue
		}
		if _, err := cache.DeleteCache(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// QueuedMutation represents a persisted mutation entry with a stable Idempotency-Key.
type QueuedMutation[T any] struct {
	ID             string
	IdempotencyKey string
	Item           T
	Attempts       int
}

// MutationSendResult describes the HTTP-like outcome of sending a queued mutation.
type MutationSendResult struct {
	Status int
	Body   []byte
	Err    error
}

// MutationQueueOpts configures a durable MutationQueue[T].
type MutationQueueOpts[T any] struct {
	Name        string
	Codec       storage.StorageCodec[T]
	Send        func(ctx context.Context, m QueuedMutation[T]) MutationSendResult
	OnConflict  func(ctx context.Context, local T, serverBody []byte) (resolved T, retry bool, err error)
	OnRollback  func(ctx context.Context, item T, status int, err error)
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
	MaxRetries  int
	Sleep       func(ctx context.Context, d time.Duration) error
	Jitter      func(d time.Duration) time.Duration
}

// MutationQueue is a durable offline-first mutation queue with idempotency keys,
// single-tab leader coordination, 401/403 pause, 409 conflict resolution,
// 400/422 dead-letter rollback, and 5xx exponential backoff with jitter.
type MutationQueue[T any] struct {
	// persistMu serializes storage writes (storeSig.Set) and reads (storeSig.Reload)
	// with q.items mutations so concurrent Enqueue/Flush/reload calls never commit
	// stale snapshots out of order. Lock order: persistMu -> mu (never reversed).
	// Reactive signal notifications (pendingSig/deadSig) run outside both locks in
	// flushSignals so re-entrant WatchSync callbacks cannot deadlock.
	persistMu     sync.Mutex
	mu            sync.Mutex
	opts          MutationQueueOpts[T]
	codec         storage.StorageCodec[T]
	storeSig      *storage.StoredSignal[string]
	items         []QueuedMutation[T]
	deadLetters   []QueuedMutation[T]
	stateVer      uint64
	sigFlushedVer uint64
	sigFlushing   bool
	pendingSig    *rx.Signal[int]
	deadSig       *rx.Signal[int]
	pausedSig     *rx.Signal[bool]
	lockName      string
	leader        leaderCoord
}

// NewMutationQueue creates or restores a durable MutationQueue[T] from storage.
func NewMutationQueue[T any](ctx context.Context, opts MutationQueueOpts[T]) (*MutationQueue[T], error) {
	if opts.Send == nil {
		return nil, ErrNoSendFunc
	}
	if opts.Name == "" {
		opts.Name = "fw-mutations"
	}
	if opts.BaseBackoff <= 0 {
		opts.BaseBackoff = 250 * time.Millisecond
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = 30 * time.Second
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 5
	}
	if opts.Sleep == nil {
		opts.Sleep = defaultSleep
	}
	if opts.Jitter == nil {
		opts.Jitter = defaultJitter
	}

	var zero T
	codec := opts.Codec
	if codec == nil {
		codec = defaultMutationCodec(zero)
	}
	if codec == nil {
		return nil, ErrNoCodec
	}

	storeKey := "fw:mq:" + opts.Name
	storeSig := storage.LocalSignal[string](ctx, storeKey, "")
	restored, err := decodeQueue(storeSig.Peek(), codec)
	if err != nil {
		restored = nil
	}

	q := &MutationQueue[T]{
		opts:       opts,
		codec:      codec,
		storeSig:   storeSig,
		items:      restored,
		pendingSig: rx.New(len(restored)),
		deadSig:    rx.New(0),
		pausedSig:  rx.New(false),
		lockName:   "fw-mq-lock-" + opts.Name,
	}
	q.leader = newLeaderCoord(ctx, q.lockName, func() {
		q.reloadFromStorage()
	})
	onBackgroundSync(ctx, q.syncTag(), func() {
		_ = q.Flush(ctx)
	})
	registerCleanup(ctx, func() {
		if q.leader != nil {
			q.leader.close()
		}
	})
	return q, nil
}

func (q *MutationQueue[T]) syncTag() string {
	return "fw-mq-" + q.opts.Name
}

// PendingCount returns the reactive count of pending mutations in the queue.
func (q *MutationQueue[T]) PendingCount(t *rx.Track) int {
	return q.pendingSig.Get(t)
}

// DeadLetterCount returns the reactive count of dead-lettered mutations.
func (q *MutationQueue[T]) DeadLetterCount(t *rx.Track) int {
	return q.deadSig.Get(t)
}

// IsPaused reports whether the queue is paused due to a 401/403 response.
func (q *MutationQueue[T]) IsPaused(t *rx.Track) bool {
	return q.pausedSig.Get(t)
}

// Enqueue persists item with a generated UUID Idempotency-Key.
func (q *MutationQueue[T]) Enqueue(ctx context.Context, item T) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	uuid, err := crypto.RandomUUID()
	if err != nil {
		return err
	}
	q.persistMu.Lock()
	q.mu.Lock()
	mut := QueuedMutation[T]{
		ID:             uuid,
		IdempotencyKey: uuid,
		Item:           item,
	}
	q.items = append(q.items, mut)
	raw, err := encodeQueue(q.items, q.codec)
	if err != nil {
		q.items = q.items[:len(q.items)-1]
		q.mu.Unlock()
		q.persistMu.Unlock()
		return err
	}
	q.stateVer++
	q.mu.Unlock()
	q.storeSig.Set(raw)
	if err := q.storeSig.Err(rx.Untracked()); err != nil {
		// The mutation is not durable, so it must not stay queued where a
		// retry would send it twice. Drop it by ID and report the failure.
		q.mu.Lock()
		for i := range q.items {
			if q.items[i].ID == uuid {
				q.items = append(q.items[:i], q.items[i+1:]...)
				break
			}
		}
		q.stateVer++
		q.mu.Unlock()
		q.persistMu.Unlock()
		q.flushSignals()
		return err
	}
	q.persistMu.Unlock()

	q.flushSignals()
	q.leader.notify()
	registerBackgroundSyncBestEffort(ctx, q.syncTag())
	return nil
}

// Resume unpauses the queue after re-authentication and flushes pending items.
func (q *MutationQueue[T]) Resume(ctx context.Context) error {
	q.pausedSig.Set(false)
	return q.Flush(ctx)
}

// Flush drains queued mutations under single-tab leader coordination.
func (q *MutationQueue[T]) Flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if q.pausedSig.Peek() {
		return ErrQueuePaused
	}
	return q.leader.withLock(ctx, func() error {
		return q.flushLocked(ctx)
	})
}

func (q *MutationQueue[T]) flushLocked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q.reloadFromStorage()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// A 401/403 may have paused the queue while this caller waited for
		// the leader lock; re-check so a paused queue sends nothing.
		if q.pausedSig.Peek() {
			return ErrQueuePaused
		}
		q.mu.Lock()
		if len(q.items) == 0 {
			q.mu.Unlock()
			return nil
		}
		head := q.items[0]
		q.mu.Unlock()

		res := q.opts.Send(ctx, head)
		status := res.Status

		// 2xx success: dequeue and continue.
		if res.Err == nil && status >= 200 && status < 300 {
			q.dequeueHead(head.ID)
			q.leader.notify()
			continue
		}

		// 401 / 403: pause and preserve edits.
		if status == 401 || status == 403 {
			q.pausedSig.Set(true)
			return ErrQueuePaused
		}

		// 409: invoke typed OnConflict handler.
		if status == 409 {
			if q.opts.OnConflict == nil {
				q.deadLetter(head, status, res.Err)
				continue
			}
			resolved, retry, cErr := q.opts.OnConflict(ctx, head.Item, res.Body)
			if cErr != nil {
				q.deadLetter(head, status, cErr)
				continue
			}
			if retry {
				head.Item = resolved
				head.Attempts++
				if head.Attempts >= q.opts.MaxRetries {
					dropErr := res.Err
					if dropErr == nil {
						dropErr = errors.New("pwa: 409 conflict max retries exceeded")
					}
					q.deadLetter(head, status, dropErr)
					continue
				}
				q.updateHead(head.ID, func(m *QueuedMutation[T]) {
					m.Item = resolved
					m.Attempts = head.Attempts
				})
				q.leader.notify()
				delay := q.backoffDelay(head.Attempts)
				if err := q.opts.Sleep(ctx, delay); err != nil {
					return err
				}
				continue
			}
			q.dequeueHead(head.ID)
			q.leader.notify()
			continue
		}

		// 400 / 422: dead-letter and call OnRollback.
		if status == 400 || status == 422 {
			q.deadLetter(head, status, res.Err)
			continue
		}

		// 5xx or transport error: exponential backoff + jitter up to MaxRetries.
		head.Attempts++
		if head.Attempts >= q.opts.MaxRetries {
			q.deadLetter(head, status, res.Err)
			continue
		}
		q.updateHead(head.ID, func(m *QueuedMutation[T]) {
			m.Attempts = head.Attempts
		})

		delay := q.backoffDelay(head.Attempts)
		if err := q.opts.Sleep(ctx, delay); err != nil {
			return err
		}
	}
}

func (q *MutationQueue[T]) dequeueHead(id string) bool {
	q.persistMu.Lock()
	q.mu.Lock()
	changed := false
	var raw string
	if len(q.items) > 0 && q.items[0].ID == id {
		removed := q.items[0]
		remaining := q.items[1:]
		if len(remaining) == 0 {
			remaining = nil
		}
		var err error
		raw, err = encodeQueue(remaining, q.codec)
		if err == nil {
			var zero QueuedMutation[T]
			q.items[0] = zero
			q.items = remaining
			q.stateVer++
			changed = true
		} else {
			q.items[0] = removed
		}
	}
	q.mu.Unlock()
	if changed {
		q.storeSig.Set(raw)
	}
	q.persistMu.Unlock()
	if changed {
		q.flushSignals()
	}
	return changed
}

func (q *MutationQueue[T]) updateHead(id string, update func(*QueuedMutation[T])) bool {
	q.persistMu.Lock()
	q.mu.Lock()
	changed := false
	var raw string
	if len(q.items) > 0 && q.items[0].ID == id {
		prev := q.items[0]
		update(&q.items[0])
		var err error
		raw, err = encodeQueue(q.items, q.codec)
		if err == nil {
			q.stateVer++
			changed = true
		} else {
			q.items[0] = prev
		}
	}
	q.mu.Unlock()
	if changed {
		q.storeSig.Set(raw)
	}
	q.persistMu.Unlock()
	if changed {
		q.flushSignals()
	}
	return changed
}

func (q *MutationQueue[T]) deadLetter(head QueuedMutation[T], status int, err error) {
	q.persistMu.Lock()
	q.mu.Lock()
	changed := false
	var raw string
	if len(q.items) > 0 && q.items[0].ID == head.ID {
		remaining := q.items[1:]
		if len(remaining) == 0 {
			remaining = nil
		}
		var pErr error
		raw, pErr = encodeQueue(remaining, q.codec)
		if pErr == nil {
			var zero QueuedMutation[T]
			q.items[0] = zero
			q.items = remaining
			q.deadLetters = append(q.deadLetters, head)
			q.stateVer++
			changed = true
		}
	}
	q.mu.Unlock()
	if changed {
		q.storeSig.Set(raw)
	}
	q.persistMu.Unlock()

	if changed {
		q.flushSignals()
	}
	q.leader.notify()
	if q.opts.OnRollback != nil {
		q.opts.OnRollback(context.Background(), head.Item, status, err)
	}
}

func (q *MutationQueue[T]) backoffDelay(attempt int) time.Duration {
	d := q.opts.BaseBackoff
	for i := 1; i < attempt; i++ {
		if d >= q.opts.MaxBackoff/2 {
			d = q.opts.MaxBackoff
			break
		}
		d *= 2
	}
	if d > q.opts.MaxBackoff {
		d = q.opts.MaxBackoff
	}
	return q.opts.Jitter(d)
}

func (q *MutationQueue[T]) flushSignals() {
	for {
		q.mu.Lock()
		if q.sigFlushing || q.sigFlushedVer == q.stateVer {
			q.mu.Unlock()
			return
		}
		q.sigFlushing = true
		pending := len(q.items)
		dead := len(q.deadLetters)
		q.sigFlushedVer = q.stateVer
		q.mu.Unlock()

		q.pendingSig.Set(pending)
		q.deadSig.Set(dead)

		q.mu.Lock()
		q.sigFlushing = false
		done := q.sigFlushedVer == q.stateVer
		q.mu.Unlock()
		if done {
			return
		}
	}
}

func (q *MutationQueue[T]) reloadFromStorage() {
	q.persistMu.Lock()
	q.storeSig.Reload()
	restored, err := decodeQueue(q.storeSig.Peek(), q.codec)
	if err != nil {
		q.persistMu.Unlock()
		return
	}
	q.mu.Lock()
	q.items = restored
	q.stateVer++
	q.mu.Unlock()
	q.persistMu.Unlock()
	q.flushSignals()
}

func registerCleanup(ctx context.Context, fn func()) {
	if fn == nil || ctx == nil {
		return
	}
	var once sync.Once
	run := func() {
		once.Do(fn)
	}
	var stopAfter func() bool
	if ctx.Done() != nil {
		stopAfter = context.AfterFunc(ctx, run)
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			if stopAfter != nil {
				stopAfter()
			}
			run()
		})
	}
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func defaultJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	b, err := crypto.RandomBytes(1)
	if err != nil || len(b) == 0 {
		return d
	}
	// +/- 20% jitter without math/rand, using quotient/remainder to avoid
	// signed int64 overflow when d > math.MaxInt64/120.
	factor := time.Duration(80 + int(b[0])%41) // [80, 120]
	q, r := d/100, d%100
	rem := (r * factor) / 100
	if q > (math.MaxInt64-rem)/factor {
		return math.MaxInt64
	}
	return q*factor + rem
}

// validateSWURL normalizes swURL per WHATWG URL §4.3 (trimming leading/trailing
// C0 controls and ASCII space, stripping embedded tab/LF/CR) before rejecting
// empty URLs or dangerous script schemes (javascript:, vbscript:, data:).
func validateSWURL(swURL string) error {
	start := 0
	end := len(swURL)
	for start < end && (swURL[start] <= 0x20 || swURL[start] == 0x7f) {
		start++
	}
	for end > start && (swURL[end-1] <= 0x20 || swURL[end-1] == 0x7f) {
		end--
	}
	if start >= end {
		return ErrInvalidURL
	}
	var scheme [16]byte
	schemeLen := 0
	badSchemeChar := false
	for i := start; i < end; i++ {
		c := swURL[i]
		if c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if c == ':' {
			if schemeLen == 0 || badSchemeChar {
				return ErrInvalidURL
			}
			if schemeLen <= len(scheme) {
				s := string(scheme[:schemeLen])
				if s == "javascript" || s == "vbscript" || s == "data" {
					return ErrInvalidURL
				}
			}
			return nil
		}
		if c == '/' || c == '?' || c == '#' {
			return nil
		}
		if c <= 0x20 || c == 0x7f {
			badSchemeChar = true
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if schemeLen < len(scheme) {
			scheme[schemeLen] = c
		}
		schemeLen++
	}
	return nil
}

func defaultMutationCodec[T any](zero T) storage.StorageCodec[T] {
	switch any(zero).(type) {
	case string:
		return any(storage.StringCodec).(storage.StorageCodec[T])
	case int:
		return any(storage.IntCodec).(storage.StorageCodec[T])
	case bool:
		return any(storage.BoolCodec).(storage.StorageCodec[T])
	case float64:
		return any(storage.Float64Codec).(storage.StorageCodec[T])
	default:
		return nil
	}
}

func encodeQueue[T any](items []QueuedMutation[T], codec storage.StorageCodec[T]) (string, error) {
	if len(items) == 0 {
		return "", nil
	}
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(items)))
	b.WriteByte(':')
	for _, it := range items {
		payload, err := codec.Encode(it.Item)
		if err != nil {
			return "", err
		}
		writeLenStr(&b, it.ID)
		writeLenStr(&b, it.IdempotencyKey)
		writeLenStr(&b, strconv.Itoa(it.Attempts))
		writeLenStr(&b, payload)
	}
	return b.String(), nil
}

func decodeQueue[T any](raw string, codec storage.StorageCodec[T]) ([]QueuedMutation[T], error) {
	if raw == "" {
		return nil, nil
	}
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return nil, errors.New("pwa: corrupt queue")
	}
	count, err := strconv.Atoi(raw[:colon])
	if err != nil || count < 0 {
		return nil, errors.New("pwa: corrupt queue count")
	}
	pos := colon + 1
	// Each encoded entry requires at least four "0:" length prefixes (8 bytes);
	// reject counts exceeding remaining input capacity before preallocating.
	const minEncodedMutationBytes = 8
	if count > (len(raw)-pos)/minEncodedMutationBytes {
		return nil, errors.New("pwa: corrupt queue count")
	}
	out := make([]QueuedMutation[T], 0, count)
	for i := 0; i < count; i++ {
		var id, key, attStr, payload string
		var ok bool
		if id, pos, ok = readLenStr(raw, pos); !ok {
			return nil, errors.New("pwa: corrupt queue id")
		}
		if key, pos, ok = readLenStr(raw, pos); !ok {
			return nil, errors.New("pwa: corrupt queue key")
		}
		if attStr, pos, ok = readLenStr(raw, pos); !ok {
			return nil, errors.New("pwa: corrupt queue attempts")
		}
		if payload, pos, ok = readLenStr(raw, pos); !ok {
			return nil, errors.New("pwa: corrupt queue payload")
		}
		att, err := strconv.Atoi(attStr)
		if err != nil {
			return nil, err
		}
		item, err := codec.Decode(payload)
		if err != nil {
			return nil, err
		}
		out = append(out, QueuedMutation[T]{
			ID:             id,
			IdempotencyKey: key,
			Attempts:       att,
			Item:           item,
		})
	}
	return out, nil
}

func writeLenStr(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
}

func readLenStr(s string, pos int) (string, int, bool) {
	if pos < 0 || pos >= len(s) {
		return "", pos, false
	}
	colon := strings.IndexByte(s[pos:], ':')
	if colon <= 0 {
		return "", pos, false
	}
	n, err := strconv.Atoi(s[pos : pos+colon])
	if err != nil || n < 0 {
		return "", pos, false
	}
	start := pos + colon + 1
	// Compare against remaining bytes before adding to start to prevent int overflow.
	if n > len(s)-start {
		return "", pos, false
	}
	end := start + n
	return s[start:end], end, true
}
