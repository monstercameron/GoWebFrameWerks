package mcpserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrLeaseConflict indicates an MCP write-lease conflict (exit code 5).
var ErrLeaseConflict = errors.New("mcp write-lease conflict")

const maxLeaseTTLSec = 300

// Lease describes an active MCP write lease.
type Lease struct {
	LeaseID    string `json:"leaseId"`
	Holder     string `json:"holder"`
	Reason     string `json:"reason,omitempty"`
	TTLSec     int    `json:"ttlSec"`
	AcquiredAt string `json:"acquiredAt"`
	ExpiresAt  string `json:"expiresAt"`
}

type leaseManager struct {
	mu         sync.Mutex
	projectDir string
	active     *Lease
	expiresAt  time.Time
}

func newLeaseManager(projectDir string) *leaseManager {
	return &leaseManager{projectDir: projectDir}
}

func (m *leaseManager) expireLocked(now time.Time) {
	if m.active != nil && now.After(m.expiresAt) {
		m.active = nil
		m.removeLockFile()
	}
}

func (m *leaseManager) Status() *Lease {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(time.Now())
	if m.active == nil {
		return nil
	}
	cp := *m.active
	return &cp
}

func (m *leaseManager) Acquire(holder, reason string, ttlSec int) (Lease, error, int) {
	if holder == "" {
		holder = "anonymous"
	}
	if ttlSec <= 0 {
		ttlSec = 60
	}
	if ttlSec > maxLeaseTTLSec {
		return Lease{}, fmt.Errorf("ttlSec must be <= %d (got %d)", maxLeaseTTLSec, ttlSec), CodeInvalidParams
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	m.expireLocked(now)

	if m.active != nil {
		return Lease{}, fmt.Errorf("%w: held by %q until %s", ErrLeaseConflict, m.active.Holder, m.active.ExpiresAt), CodeLeaseConflict
	}

	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Lease{}, err, CodeInternalError
	}
	exp := now.Add(time.Duration(ttlSec) * time.Second)
	lease := Lease{
		LeaseID:    "lease-" + hex.EncodeToString(raw[:]),
		Holder:     holder,
		Reason:     reason,
		TTLSec:     ttlSec,
		AcquiredAt: now.Format(time.RFC3339),
		ExpiresAt:  exp.Format(time.RFC3339),
	}
	m.active = &lease
	m.expiresAt = exp
	m.writeLockFile(lease)
	return lease, nil, 0
}

func (m *leaseManager) Renew(leaseID string, ttlSec int) (Lease, error, int) {
	if ttlSec <= 0 {
		ttlSec = 60
	}
	if ttlSec > maxLeaseTTLSec {
		return Lease{}, fmt.Errorf("ttlSec must be <= %d (got %d)", maxLeaseTTLSec, ttlSec), CodeInvalidParams
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	m.expireLocked(now)

	if m.active == nil {
		return Lease{}, errors.New("no active write lease"), CodeLeaseRequired
	}
	if m.active.LeaseID != leaseID {
		return Lease{}, fmt.Errorf("%w: leaseId %q does not match active lease", ErrLeaseConflict, leaseID), CodeLeaseConflict
	}
	exp := now.Add(time.Duration(ttlSec) * time.Second)
	m.active.TTLSec = ttlSec
	m.active.ExpiresAt = exp.Format(time.RFC3339)
	m.expiresAt = exp
	m.writeLockFile(*m.active)
	return *m.active, nil, 0
}

func (m *leaseManager) Release(leaseID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(time.Now().UTC())
	if leaseID == "" {
		return fmt.Errorf("%w: leaseId is required", ErrLeaseConflict)
	}
	if m.active == nil {
		return nil
	}
	if m.active.LeaseID != leaseID {
		return fmt.Errorf("%w: leaseId %q does not match active lease", ErrLeaseConflict, leaseID)
	}
	m.active = nil
	m.removeLockFile()
	return nil
}

func (m *leaseManager) Require(leaseID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(time.Now().UTC())
	if m.active == nil {
		return CodeLeaseRequired, errors.New("active write lease required (call fw_lease_acquire first)")
	}
	if leaseID == "" || leaseID != m.active.LeaseID {
		return CodeLeaseConflict, fmt.Errorf("%w: invalid or missing leaseId", ErrLeaseConflict)
	}
	return 0, nil
}

func (m *leaseManager) writeLockFile(l Lease) {
	if m.projectDir == "" {
		return
	}
	dir := filepath.Join(m.projectDir, ".fw", "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "write.lock"), append(b, '\n'), 0o600)
}

func (m *leaseManager) removeLockFile() {
	if m.projectDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(m.projectDir, ".fw", "locks", "write.lock"))
}
