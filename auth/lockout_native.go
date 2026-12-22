//go:build !js || !wasm

package auth

import (
	"container/list"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/ratelimit"
)

// LockoutFullTablePolicy controls how AccountLockout handles unknown account
// keys when all MaxEntries slots are occupied by actively locked entries.
// Actively locked accounts are never evicted under any policy (SEC-6).
type LockoutFullTablePolicy int

const (
	// LockoutFallbackIP (default) preserves all actively locked accounts while
	// preventing site-wide login denial of service: unknown keys under full-table
	// saturation are NOT globally locked out; instead per-IP rate limiting (with
	// IPv6 /64 grouping) throttles flooding IPs via CheckIP / RecordFailureIP /
	// CheckRequest / RecordFailureRequest while legitimate users on normal IPs
	// can still log in (SEC-12).
	LockoutFallbackIP LockoutFullTablePolicy = iota
	// LockoutFailOpen preserves all actively locked accounts and allows unknown
	// keys without global lockout or IP fallback throttling when the table is
	// 100% full of actively locked entries.
	LockoutFailOpen
	// LockoutFailClosed preserves all actively locked accounts and fails closed
	// for unknown keys until the earliest active lockout expires. Intended as an
	// explicit opt-in for high-security single-tenant deployments.
	LockoutFailClosed
)

// LockoutConfig configures brute-force / failed-login AccountLockout behavior.
//
// In production, call CheckRequest / RecordFailureRequest (or CheckIP /
// RecordFailureIP) so per-IP rate limiting throttles table-flooding IPs without
// locking out legitimate users under full-table saturation.
type LockoutConfig struct {
	// MaxAttempts is the number of failures within Window that triggers a lockout.
	// Defaults to 5 when <= 0.
	MaxAttempts int
	// Window is the rolling duration in which failures accumulate before resetting.
	// Defaults to 15m when <= 0.
	Window time.Duration
	// BaseLockout is the initial lockout duration upon reaching MaxAttempts.
	// Defaults to 1m when <= 0.
	BaseLockout time.Duration
	// MaxLockout caps exponential backoff lockout durations.
	// Defaults to 1h when <= 0 (or BaseLockout if BaseLockout > MaxLockout).
	MaxLockout time.Duration
	// MaxEntries bounds the maximum number of keys tracked in memory.
	// Defaults to 10000 when <= 0.
	// Actively locked entries are never evicted to make room for new keys;
	// FullTablePolicy controls how unknown keys are handled when all slots are
	// actively locked.
	MaxEntries int
	// FullTablePolicy controls behavior for unknown keys when all MaxEntries
	// slots are actively locked. Defaults to LockoutFallbackIP (zero value).
	FullTablePolicy LockoutFullTablePolicy
	// IPRate is the steady-state per-IP token refill rate (attempts/second)
	// used by LockoutFallbackIP. Defaults to 1.0 when <= 0.
	IPRate float64
	// IPBurst is the per-IP failure/fallback burst allowed before throttling
	// under LockoutFallbackIP. Defaults to 10 (or 2*MaxAttempts if larger) when <= 0.
	IPBurst int
	// TrustedProxyCIDRs optionally specifies trusted reverse-proxy CIDRs or IPs
	// for extracting client IPs from X-Forwarded-For in CheckRequest /
	// RecordFailureRequest. When empty, only r.RemoteAddr is used.
	TrustedProxyCIDRs []string
	// Now optionally overrides the clock for deterministic testing.
	Now func() time.Time
	// Logger optionally receives structured security events (account lockouts
	// and full-table fallback throttling).
	Logger *slog.Logger
}

type lockoutEntry struct {
	key          string
	attempts     int
	windowStart  time.Time
	lockoutCount int
	lockedUntil  time.Time
	lastSeen     time.Time
	inLockedList bool
	elem         *list.Element
}

// AccountLockout is a thread-safe, memory-bounded brute-force failed-login
// tracker with exponential backoff lockouts.
//
// Eviction policy (anti-flooding):
//   - Expired entries (elapsed lockouts past Window and stale attempt windows)
//     are swept first.
//   - If still at MaxEntries, only unlocked entries are evicted (oldest first).
//   - Actively locked entries (now < lockedUntil) are NEVER evicted (SEC-6).
//   - If the entire table is filled with actively locked entries, FullTablePolicy
//     determines handling for unknown keys: by default (LockoutFallbackIP),
//     unknown keys are NOT globally locked out and per-IP rate limiting (with
//     IPv6 /64 grouping) throttles flooding IPs (SEC-12).
type AccountLockout struct {
	maxAttempts     int
	window          time.Duration
	baseLockout     time.Duration
	maxLockout      time.Duration
	maxEntries      int
	fullTablePolicy LockoutFullTablePolicy
	ipLimiter       *ratelimit.Limiter
	ipKeyFn         func(*http.Request) string
	now             func() time.Time
	logger          atomic.Pointer[slog.Logger]

	mu             sync.Mutex
	entries        map[string]*lockoutEntry
	unlockedOrder  *list.List // front = most recently touched unlocked, back = oldest unlocked
	lockedOrder    *list.List // entries placed here when actively locked; never evicted while active
	minLockedUntil time.Time  // lower bound on earliest lockedUntil in lockedOrder
}

// NewAccountLockout constructs an AccountLockout with normalized defaults.
func NewAccountLockout(cfg LockoutConfig) *AccountLockout {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = defaultLockoutMaxAttempts
	}
	if cfg.Window <= 0 {
		cfg.Window = defaultLockoutWindow
	}
	if cfg.BaseLockout <= 0 {
		cfg.BaseLockout = defaultLockoutBase
	}
	if cfg.MaxLockout <= 0 {
		cfg.MaxLockout = defaultLockoutMax
	}
	if cfg.MaxLockout < cfg.BaseLockout {
		cfg.MaxLockout = cfg.BaseLockout
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultLockoutMaxEntries
	}
	policy := cfg.FullTablePolicy
	if policy != LockoutFallbackIP && policy != LockoutFailOpen && policy != LockoutFailClosed {
		policy = LockoutFallbackIP
	}
	var ipLimiter *ratelimit.Limiter
	if policy == LockoutFallbackIP {
		ipRate := cfg.IPRate
		if ipRate <= 0 {
			ipRate = defaultLockoutIPRate
		}
		ipBurst := cfg.IPBurst
		if ipBurst <= 0 {
			ipBurst = defaultLockoutIPBurst
			if cfg.MaxAttempts*2 > ipBurst {
				ipBurst = cfg.MaxAttempts * 2
			}
		}
		maxIPKeys := cfg.MaxEntries
		if maxIPKeys < defaultLockoutMaxEntries {
			maxIPKeys = defaultLockoutMaxEntries
		}
		ipLimiter = ratelimit.New(ratelimit.Config{
			RatePerSec: ipRate,
			Burst:      ipBurst,
			MaxKeys:    maxIPKeys,
		})
	}
	ipKeyFn := ratelimit.ClientIPKey
	if len(cfg.TrustedProxyCIDRs) > 0 {
		ipKeyFn = ratelimit.TrustedProxyKeyFunc(cfg.TrustedProxyCIDRs...)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	al := &AccountLockout{
		maxAttempts:     cfg.MaxAttempts,
		window:          cfg.Window,
		baseLockout:     cfg.BaseLockout,
		maxLockout:      cfg.MaxLockout,
		maxEntries:      cfg.MaxEntries,
		fullTablePolicy: policy,
		ipLimiter:       ipLimiter,
		ipKeyFn:         ipKeyFn,
		now:             nowFn,
		entries:         make(map[string]*lockoutEntry),
		unlockedOrder:   list.New(),
		lockedOrder:     list.New(),
	}
	al.SetLogger(cfg.Logger)
	return al
}

// SetLogger attaches or clears a structured *slog.Logger for account lockout
// security events. It is safe for concurrent use.
func (a *AccountLockout) SetLogger(l *slog.Logger) {
	if a == nil {
		return
	}
	a.logger.Store(l)
}

func (p LockoutFullTablePolicy) String() string {
	switch p {
	case LockoutFailClosed:
		return "fail_closed"
	case LockoutFailOpen:
		return "fail_open"
	default:
		return "fallback_ip"
	}
}

func (a *AccountLockout) logTableFull(ipKey string, throttled bool, retry time.Duration) {
	if a == nil {
		return
	}
	if l := a.logger.Load(); l != nil {
		l.Warn("auth lockout table full",
			"event", "auth_lockout_table_full",
			"policy", a.fullTablePolicy.String(),
			"ip", ipKey,
			"throttled", throttled,
			"retry_after_sec", retryAfterSec(retry),
		)
	}
}

func isEntryLockedAt(entry *lockoutEntry, now time.Time) bool {
	return !entry.lockedUntil.IsZero() && now.Before(entry.lockedUntil)
}

func (a *AccountLockout) removeEntryLocked(entry *lockoutEntry) {
	if entry.elem != nil {
		if entry.inLockedList {
			a.lockedOrder.Remove(entry.elem)
			if a.lockedOrder.Len() == 0 {
				a.minLockedUntil = time.Time{}
			}
		} else {
			a.unlockedOrder.Remove(entry.elem)
		}
		entry.elem = nil
	}
	delete(a.entries, entry.key)
}

func (a *AccountLockout) moveToUnlockedLocked(entry *lockoutEntry) {
	if entry.inLockedList {
		if entry.elem != nil {
			a.lockedOrder.Remove(entry.elem)
			if a.lockedOrder.Len() == 0 {
				a.minLockedUntil = time.Time{}
			}
		}
		entry.inLockedList = false
		entry.elem = a.unlockedOrder.PushFront(entry)
	} else if entry.elem != nil {
		a.unlockedOrder.MoveToFront(entry.elem)
	} else {
		entry.elem = a.unlockedOrder.PushFront(entry)
	}
}

func (a *AccountLockout) moveToLockedLocked(entry *lockoutEntry) {
	if !entry.inLockedList {
		if entry.elem != nil {
			a.unlockedOrder.Remove(entry.elem)
		}
		entry.inLockedList = true
		entry.elem = a.lockedOrder.PushFront(entry)
	} else if entry.elem != nil {
		a.lockedOrder.MoveToFront(entry.elem)
	} else {
		entry.elem = a.lockedOrder.PushFront(entry)
	}
	if a.minLockedUntil.IsZero() || entry.lockedUntil.Before(a.minLockedUntil) {
		a.minLockedUntil = entry.lockedUntil
	}
}

func (a *AccountLockout) sweepLockedOrderLocked(now time.Time) {
	if a.lockedOrder.Len() == 0 {
		a.minLockedUntil = time.Time{}
		return
	}
	var newMin time.Time
	for elem := a.lockedOrder.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*lockoutEntry)
		if !isEntryLockedAt(entry, now) {
			a.lockedOrder.Remove(elem)
			entry.inLockedList = false
			entry.elem = nil
			if a.isEntryExpiredLocked(entry, now) {
				delete(a.entries, entry.key)
			} else {
				entry.elem = a.unlockedOrder.PushFront(entry)
			}
		} else if newMin.IsZero() || entry.lockedUntil.Before(newMin) {
			newMin = entry.lockedUntil
		}
		elem = prev
	}
	a.minLockedUntil = newMin
}

func (a *AccountLockout) saturatedRetryAfterLocked(now time.Time) (bool, time.Duration) {
	if len(a.entries) < a.maxEntries || a.unlockedOrder.Len() > 0 {
		return false, 0
	}
	// All maxEntries slots are in lockedOrder; sweep any newly expired lockouts.
	a.sweepLockedOrderLocked(now)
	if len(a.entries) < a.maxEntries || a.unlockedOrder.Len() > 0 {
		return false, 0
	}
	retry := a.baseLockout
	if !a.minLockedUntil.IsZero() && now.Before(a.minLockedUntil) {
		retry = a.minLockedUntil.Sub(now)
	}
	return true, retry
}

func (a *AccountLockout) requestIPKey(r *http.Request) string {
	if a == nil || r == nil {
		return ""
	}
	if a.ipKeyFn != nil {
		return a.ipKeyFn(r)
	}
	return ratelimit.ClientIPKey(r)
}

func (a *AccountLockout) handleSaturatedUnknown(ipKey string, now time.Time, satRetry time.Duration) (bool, time.Duration) {
	switch a.fullTablePolicy {
	case LockoutFailClosed:
		a.logTableFull(ipKey, true, satRetry)
		return true, satRetry
	case LockoutFailOpen:
		a.logTableFull(ipKey, false, 0)
		return false, 0
	default: // LockoutFallbackIP
		if a.ipLimiter == nil {
			// Never silently fail open if the fallback limiter is unavailable.
			a.logTableFull(ipKey, true, satRetry)
			return true, satRetry
		}
		limitKey := ipKey
		if limitKey == "" {
			// Route legacy callers without client IP through a dedicated
			// fallback bucket so full-table saturation never fails open (SEC-13).
			limitKey = noIPLockoutBucket
		}
		if allowed, retry := a.ipLimiter.AllowAt(limitKey, now); !allowed {
			a.logTableFull(limitKey, true, retry)
			return true, retry
		}
		a.logTableFull(limitKey, false, 0)
		return false, 0
	}
}

// Check reports whether key is currently locked out and the remaining duration
// until it may retry.
//
// When all MaxEntries slots are occupied by actively locked entries under the
// default LockoutFallbackIP policy, unknown keys are throttled through a shared
// fallback bucket ("__no_ip__") instead of failing open. Prefer CheckIP or
// CheckRequest in production for per-IP isolation so one flooding client cannot
// exhaust the shared fallback bucket for others.
func (a *AccountLockout) Check(key string) (locked bool, retryAfter time.Duration) {
	return a.checkWithIP(key, "")
}

// CheckIP reports whether accountKey is currently locked out or (under
// LockoutFallbackIP when all MaxEntries slots are actively locked) whether
// clientIP is currently throttled by the per-IP fallback rate limiter.
// IPv6 addresses are automatically grouped by /64 prefix.
func (a *AccountLockout) CheckIP(accountKey, clientIP string) (locked bool, retryAfter time.Duration) {
	return a.checkWithIP(accountKey, clientIP)
}

// CheckRequest extracts the client IP from r (respecting TrustedProxyCIDRs if
// configured, otherwise r.RemoteAddr) and delegates to CheckIP.
func (a *AccountLockout) CheckRequest(r *http.Request, accountKey string) (locked bool, retryAfter time.Duration) {
	return a.checkWithIP(accountKey, a.requestIPKey(r))
}

func (a *AccountLockout) checkWithIP(key, clientIP string) (locked bool, retryAfter time.Duration) {
	if a == nil || key == "" {
		return false, 0
	}
	now := a.now()
	ipKey := ""
	if clientIP != "" {
		ipKey = ratelimit.NormalizeIPKey(clientIP)
	}

	a.mu.Lock()
	entry, ok := a.entries[key]
	if ok {
		if isEntryLockedAt(entry, now) {
			retry := entry.lockedUntil.Sub(now)
			a.mu.Unlock()
			return true, retry
		}
		if a.isEntryExpiredLocked(entry, now) {
			a.removeEntryLocked(entry)
		} else if entry.inLockedList {
			a.moveToUnlockedLocked(entry)
		}
		a.mu.Unlock()
		return false, 0
	}

	saturated, satRetry := a.saturatedRetryAfterLocked(now)
	a.mu.Unlock()
	if !saturated {
		return false, 0
	}
	return a.handleSaturatedUnknown(ipKey, now, satRetry)
}

// RecordFailure records a failed authentication attempt for key. Once
// MaxAttempts failures occur within Window, key is locked with exponential
// backoff starting at BaseLockout and capped at MaxLockout.
//
// When all MaxEntries slots are occupied by actively locked entries under the
// default LockoutFallbackIP policy, unknown keys are throttled through a shared
// fallback bucket ("__no_ip__") instead of failing open. Prefer RecordFailureIP
// or RecordFailureRequest in production for per-IP isolation so one flooding
// client cannot exhaust the shared fallback bucket for others.
func (a *AccountLockout) RecordFailure(key string) (locked bool, retryAfter time.Duration) {
	return a.recordFailureWithIP(key, "")
}

// RecordFailureIP records a failed authentication attempt for accountKey from
// clientIP. Under LockoutFallbackIP, per-IP failure tokens are tracked (with
// IPv6 /64 grouping) so flooding IPs are throttled during full-table saturation
// while legitimate users on normal IPs remain able to authenticate.
func (a *AccountLockout) RecordFailureIP(accountKey, clientIP string) (locked bool, retryAfter time.Duration) {
	return a.recordFailureWithIP(accountKey, clientIP)
}

// RecordFailureRequest extracts the client IP from r (respecting
// TrustedProxyCIDRs if configured, otherwise r.RemoteAddr) and delegates to
// RecordFailureIP.
func (a *AccountLockout) RecordFailureRequest(r *http.Request, accountKey string) (locked bool, retryAfter time.Duration) {
	return a.recordFailureWithIP(accountKey, a.requestIPKey(r))
}

func (a *AccountLockout) recordFailureWithIP(key, clientIP string) (locked bool, retryAfter time.Duration) {
	if a == nil || key == "" {
		return false, 0
	}
	now := a.now()
	ipKey := ""
	if clientIP != "" {
		ipKey = ratelimit.NormalizeIPKey(clientIP)
	}
	var (
		ipChecked bool
		ipAllowed = true
		ipRetry   time.Duration
	)
	if a.fullTablePolicy == LockoutFallbackIP && ipKey != "" && a.ipLimiter != nil {
		ipChecked = true
		ipAllowed, ipRetry = a.ipLimiter.AllowAt(ipKey, now)
	}

	a.mu.Lock()
	entry, ok := a.entries[key]
	if ok {
		// If currently locked, keep active lockout without weakening it.
		if isEntryLockedAt(entry, now) {
			entry.lastSeen = now
			a.moveToLockedLocked(entry)
			retry := entry.lockedUntil.Sub(now)
			a.mu.Unlock()
			return true, retry
		}
		if a.isEntryExpiredLocked(entry, now) {
			entry.attempts = 0
			entry.lockoutCount = 0
			entry.lockedUntil = time.Time{}
			entry.windowStart = now
		}
		entry.lastSeen = now
		a.moveToUnlockedLocked(entry)
	} else {
		if !a.evictForCapacityLocked(now) {
			// Table is 100% full of actively locked entries; never evict them (SEC-6).
			satRetry := a.baseLockout
			if !a.minLockedUntil.IsZero() && now.Before(a.minLockedUntil) {
				satRetry = a.minLockedUntil.Sub(now)
			}
			a.mu.Unlock()
			if a.fullTablePolicy == LockoutFallbackIP && ipChecked {
				if !ipAllowed {
					a.logTableFull(ipKey, true, ipRetry)
					return true, ipRetry
				}
				a.logTableFull(ipKey, false, 0)
				return false, 0
			}
			return a.handleSaturatedUnknown(ipKey, now, satRetry)
		}
		entry = &lockoutEntry{
			key:         key,
			windowStart: now,
			lastSeen:    now,
		}
		entry.elem = a.unlockedOrder.PushFront(entry)
		a.entries[key] = entry
	}

	entry.attempts++
	if entry.attempts >= a.maxAttempts {
		entry.lockoutCount++
		lockoutCount := entry.lockoutCount
		dur := a.lockoutDuration(lockoutCount)
		entry.lockedUntil = now.Add(dur)
		a.moveToLockedLocked(entry)
		a.mu.Unlock()
		if l := a.logger.Load(); l != nil {
			l.Warn("auth account locked",
				"event", "auth_account_locked",
				"subject_hash", hashSubject(key),
				"lockout_count", lockoutCount,
				"retry_after_sec", retryAfterSec(dur),
			)
		}
		return true, dur
	}
	a.mu.Unlock()
	return false, 0
}

// RecordSuccess clears all failure and lockout state for key.
func (a *AccountLockout) RecordSuccess(key string) {
	if a == nil || key == "" {
		return
	}
	a.mu.Lock()
	if entry, ok := a.entries[key]; ok {
		a.removeEntryLocked(entry)
	}
	a.mu.Unlock()
}

// Len returns the number of keys currently tracked in memory.
func (a *AccountLockout) Len() int {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	n := len(a.entries)
	a.mu.Unlock()
	return n
}

func (a *AccountLockout) isEntryExpiredLocked(entry *lockoutEntry, now time.Time) bool {
	if !entry.lockedUntil.IsZero() {
		if now.Before(entry.lockedUntil) {
			return false
		}
		return !now.Before(entry.lockedUntil.Add(a.window))
	}
	return !now.Before(entry.windowStart.Add(a.window))
}

// evictForCapacityLocked ensures len(a.entries) < a.maxEntries without ever
// evicting an actively locked entry. Returns false if all MaxEntries slots are
// occupied by actively locked entries.
func (a *AccountLockout) evictForCapacityLocked(now time.Time) bool {
	if len(a.entries) < a.maxEntries {
		return true
	}

	// Pass 1a: Sweep elapsed entries in lockedOrder only if the earliest
	// tracked lockedUntil has arrived (O(1) skip when all locks are active).
	if a.lockedOrder.Len() > 0 && (a.minLockedUntil.IsZero() || !now.Before(a.minLockedUntil)) {
		a.sweepLockedOrderLocked(now)
	}
	if len(a.entries) < a.maxEntries {
		return true
	}

	// Pass 1b: Sweep expired entries from the oldest end of unlockedOrder.
	for elem := a.unlockedOrder.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*lockoutEntry)
		if a.isEntryExpiredLocked(entry, now) {
			a.removeEntryLocked(entry)
		} else {
			// unlockedOrder is ordered by lastSeen; stop scanning once we hit
			// a non-expired entry so flooding stays O(1) amortized.
			break
		}
		elem = prev
	}
	if len(a.entries) < a.maxEntries {
		return true
	}

	// Pass 2: Evict ONLY oldest unlocked entries until capacity is available.
	for len(a.entries) >= a.maxEntries {
		oldest := a.unlockedOrder.Back()
		if oldest == nil {
			// Every remaining entry is actively locked in lockedOrder.
			return false
		}
		entry := oldest.Value.(*lockoutEntry)
		a.removeEntryLocked(entry)
	}
	return true
}

func (a *AccountLockout) lockoutDuration(lockoutCount int) time.Duration {
	d := a.baseLockout
	for i := 1; i < lockoutCount; i++ {
		if d >= a.maxLockout || d > a.maxLockout/2 {
			return a.maxLockout
		}
		d *= 2
	}
	if d > a.maxLockout {
		return a.maxLockout
	}
	return d
}
