//go:build !js || !wasm

package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/shared"
)

// SessionCookieName is the HTTP cookie name storing the HMAC-SHA256 signed session token.
const SessionCookieName = "fw_session"

// ErrTaskNotFound is returned when an update or delete targets an unknown task ID.
var ErrTaskNotFound = errors.New("task not found")

type persistedState struct {
	NextSeq int           `json:"nextSeq"`
	Tasks   []shared.Task `json:"tasks"`
}

// TaskStore is a thread-safe JSON-file-backed task repository using atomic
// temp-file + fsync + rename writes. When filePath is empty, it runs purely
// in memory for fast unit tests.
type TaskStore struct {
	mu       sync.RWMutex
	filePath string
	nextSeq  int
	tasks    []shared.Task
	nowFn    func() time.Time
}

// NewTaskStore initializes a TaskStore backed by filePath (or in-memory if
// filePath == ""). If filePath exists on disk, existing tasks are loaded;
// otherwise the store is seeded with starter tasks and persisted atomically.
func NewTaskStore(filePath string) (*TaskStore, error) {
	s := &TaskStore{
		filePath: strings.TrimSpace(filePath),
		nowFn:    func() time.Time { return time.Now().UTC() },
	}

	if s.filePath != "" {
		raw, err := os.ReadFile(s.filePath)
		if err == nil {
			var st persistedState
			if uErr := json.Unmarshal(raw, &st); uErr != nil {
				return nil, fmt.Errorf("parse task store %s: %w", s.filePath, uErr)
			}
			s.nextSeq = st.NextSeq
			s.tasks = st.Tasks
			if s.nextSeq < len(s.tasks) {
				s.nextSeq = len(s.tasks)
			}
			return s, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read task store %s: %w", s.filePath, err)
		}
	}

	now := s.nowFn().Format(time.RFC3339)
	s.nextSeq = 3
	s.tasks = []shared.Task{
		{
			ID:        "t-1",
			Title:     "Audit streaming SSR hydration markers",
			Status:    shared.StatusOpen,
			Priority:  shared.PriorityHigh,
			Assignee:  "admin",
			UpdatedAt: now,
		},
		{
			ID:        "t-2",
			Title:     "Configure HTTP/2 h2c and readiness probes",
			Status:    shared.StatusOpen,
			Priority:  shared.PriorityMedium,
			Assignee:  "demo",
			UpdatedAt: now,
		},
		{
			ID:        "t-3",
			Title:     "Verify HMAC-SHA256 session cookie tamper checks",
			Status:    shared.StatusDone,
			Priority:  shared.PriorityLow,
			Assignee:  "admin",
			UpdatedAt: now,
		},
	}

	if s.filePath != "" {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// List returns a snapshot of tasks optionally filtered by status ("open" or "done").
func (s *TaskStore) List(status string) []shared.Task {
	s.mu.RLock()
	defer s.mu.RUnlock()

	filter := strings.ToLower(strings.TrimSpace(status))
	out := make([]shared.Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		if filter != "" && t.Status != filter {
			continue
		}
		out = append(out, t)
	}
	return out
}

// Create inserts a new open task at the front of the list and atomically persists state.
func (s *TaskStore) Create(in shared.CreateTaskInput) (shared.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nextSeq++
	task := shared.Task{
		ID:        "t-" + strconv.Itoa(s.nextSeq),
		Title:     strings.TrimSpace(in.Title),
		Status:    shared.StatusOpen,
		Priority:  strings.ToLower(strings.TrimSpace(in.Priority)),
		Assignee:  strings.TrimSpace(in.Assignee),
		UpdatedAt: s.nowFn().Format(time.RFC3339),
	}

	prev := make([]shared.Task, len(s.tasks))
	copy(prev, s.tasks)

	s.tasks = append([]shared.Task{task}, s.tasks...)
	if err := s.saveLocked(); err != nil {
		s.tasks = prev
		s.nextSeq--
		return shared.Task{}, err
	}
	return task, nil
}

// Update modifies an existing task by ID and atomically persists state.
func (s *TaskStore) Update(in shared.UpdateTaskInput) (shared.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.tasks {
		if s.tasks[i].ID == in.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return shared.Task{}, ErrTaskNotFound
	}

	prev := s.tasks[idx]
	updated := shared.Task{
		ID:        prev.ID,
		Title:     strings.TrimSpace(in.Title),
		Status:    strings.ToLower(strings.TrimSpace(in.Status)),
		Priority:  strings.ToLower(strings.TrimSpace(in.Priority)),
		Assignee:  strings.TrimSpace(in.Assignee),
		UpdatedAt: s.nowFn().Format(time.RFC3339),
	}
	s.tasks[idx] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[idx] = prev
		return shared.Task{}, err
	}
	return updated, nil
}

// Delete removes a task by ID and atomically persists state.
func (s *TaskStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrTaskNotFound
	}

	prev := make([]shared.Task, len(s.tasks))
	copy(prev, s.tasks)

	s.tasks = append(s.tasks[:idx], s.tasks[idx+1:]...)
	if err := s.saveLocked(); err != nil {
		s.tasks = prev
		return err
	}
	return nil
}

func (s *TaskStore) saveLocked() error {
	if s.filePath == "" {
		return nil
	}
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create store dir %s: %w", dir, err)
	}

	payload, err := json.MarshalIndent(persistedState{
		NextSeq: s.nextSeq,
		Tasks:   s.tasks,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal task store: %w", err)
	}
	payload = append(payload, '\n')

	tmp, err := os.CreateTemp(dir, ".tasks-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp store file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp store file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp store file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp store file: %w", err)
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		return fmt.Errorf("atomic rename store file: %w", err)
	}
	cleanupTmp = false
	return nil
}

type accountRecord struct {
	User     shared.User
	Password string
}

type sessionClaims struct {
	Username    string `json:"u"`
	DisplayName string `json:"d"`
	Role        string `json:"r"`
	Exp         int64  `json:"e"`
}

// SessionManager signs and verifies HMAC-SHA256 session cookies using only
// the Go standard library (crypto/hmac, crypto/sha256, crypto/subtle).
type SessionManager struct {
	secret   []byte
	ttl      time.Duration
	accounts map[string]accountRecord
	nowFn    func() time.Time
}

// NewSessionManager creates a SessionManager with secret (or a freshly
// generated 32-byte CSPRNG secret when secret is empty).
func NewSessionManager(secret []byte, ttl time.Duration) *SessionManager {
	if len(secret) == 0 {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	} else {
		cp := make([]byte, len(secret))
		copy(cp, secret)
		secret = cp
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &SessionManager{
		secret: secret,
		ttl:    ttl,
		nowFn:  time.Now,
		accounts: map[string]accountRecord{
			"admin": {
				User: shared.User{
					Username:    "admin",
					DisplayName: "Ada Lovelace",
					Role:        "admin",
				},
				Password: "admin123",
			},
			"demo": {
				User: shared.User{
					Username:    "demo",
					DisplayName: "Grace Hopper",
					Role:        "member",
				},
				Password: "demo1234",
			},
		},
	}
}

// Authenticate verifies username and password using constant-time comparison.
func (sm *SessionManager) Authenticate(username, password string) (shared.User, bool) {
	u := strings.ToLower(strings.TrimSpace(username))
	rec, ok := sm.accounts[u]
	if !ok {
		return shared.User{}, false
	}
	if subtle.ConstantTimeCompare([]byte(password), []byte(rec.Password)) != 1 {
		return shared.User{}, false
	}
	return rec.User, true
}

// Sign encodes and signs a session token for user.
func (sm *SessionManager) Sign(user shared.User) (string, error) {
	claims := sessionClaims{
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Role:        user.Role,
		Exp:         sm.nowFn().Add(sm.ttl).Unix(),
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := sm.computeMAC(payloadB64)
	sigB64 := base64.RawURLEncoding.EncodeToString(mac)
	return payloadB64 + "." + sigB64, nil
}

// Verify checks the HMAC-SHA256 signature in constant time and validates expiration.
func (sm *SessionManager) Verify(token string) (shared.User, bool) {
	payloadB64, sigB64, ok := strings.Cut(token, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.ContainsRune(sigB64, '.') {
		return shared.User{}, false
	}
	gotSig, err := base64.RawURLEncoding.Strict().DecodeString(sigB64)
	if err != nil {
		return shared.User{}, false
	}
	wantSig := sm.computeMAC(payloadB64)
	if len(gotSig) != len(wantSig) || subtle.ConstantTimeCompare(gotSig, wantSig) != 1 {
		return shared.User{}, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(payloadB64)
	if err != nil {
		return shared.User{}, false
	}
	var claims sessionClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return shared.User{}, false
	}
	if claims.Username == "" || sm.nowFn().Unix() >= claims.Exp {
		return shared.User{}, false
	}
	return shared.User{
		Username:    claims.Username,
		DisplayName: claims.DisplayName,
		Role:        claims.Role,
	}, true
}

// VerifyHeaders extracts and verifies the session cookie from HTTP headers.
func (sm *SessionManager) VerifyHeaders(hdrs http.Header) (shared.User, bool) {
	if hdrs == nil {
		return shared.User{}, false
	}
	req := &http.Request{Header: hdrs}
	c, err := req.Cookie(SessionCookieName)
	if err != nil || c == nil || c.Value == "" {
		return shared.User{}, false
	}
	return sm.Verify(c.Value)
}

// NewSessionCookie builds a hardened HttpOnly SameSite=Lax cookie for token.
func (sm *SessionManager) NewSessionCookie(token string, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   int(sm.ttl.Seconds()),
	}
}

// ClearSessionCookie builds an expired cookie that instructs browsers to remove fw_session.
func (sm *SessionManager) ClearSessionCookie(secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	}
}

func (sm *SessionManager) computeMAC(payloadB64 string) []byte {
	mac := hmac.New(sha256.New, sm.secret)
	_, _ = mac.Write([]byte(payloadB64))
	return mac.Sum(nil)
}
