package devserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DevRuntimeInfo is written atomically to .fw/dev.json for MCP auto-discovery.
type DevRuntimeInfo struct {
	PID        int    `json:"pid"`
	Port       int    `json:"port"`
	Addr       string `json:"addr"`
	MCPToken   string `json:"mcpToken"`
	StartedAt  string `json:"startedAt"`
	ProjectDir string `json:"projectDir"`
}

type lockFilePayload struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	StartedAt string `json:"startedAt"`
}

// generateToken256 returns a 256-bit CSPRNG hex token (64 hex chars).
func generateToken256() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate 256-bit token: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

func ensureFWDir(projectDir string) (string, error) {
	fwDir := filepath.Join(projectDir, ".fw")
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		return "", fmt.Errorf("create .fw dir: %w", err)
	}
	_ = os.Chmod(fwDir, 0o700)
	return fwDir, nil
}

func acquireLock(projectDir string, pid, port int) (func(), error) {
	if projectDir == "" {
		return func() {}, nil
	}
	fwDir, err := ensureFWDir(projectDir)
	if err != nil {
		return nil, err
	}
	lockPath := filepath.Join(fwDir, "dev.lock")

	if raw, err := os.ReadFile(lockPath); err == nil {
		var existing lockFilePayload
		if json.Unmarshal(raw, &existing) == nil && existing.PID > 0 && existing.PID != pid {
			if isProcessAlive(existing.PID) {
				return nil, fmt.Errorf("%w: active dev server pid=%d port=%d", ErrPortOrLockConflict, existing.PID, existing.Port)
			}
		}
		// Stale lock: reclaim cleanly.
		_ = os.Remove(lockPath)
	}

	payload := lockFilePayload{
		PID:       pid,
		Port:      port,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if err := writeFileAtomic(lockPath, data, 0o600); err != nil {
		return nil, fmt.Errorf("write dev.lock: %w", err)
	}

	release := func() {
		// Only remove if it still belongs to us.
		if raw, err := os.ReadFile(lockPath); err == nil {
			var cur lockFilePayload
			if json.Unmarshal(raw, &cur) == nil && cur.PID == pid {
				_ = os.Remove(lockPath)
			}
		}
	}
	return release, nil
}

func writeDevJSON(projectDir string, info DevRuntimeInfo) error {
	if projectDir == "" {
		return nil
	}
	fwDir, err := ensureFWDir(projectDir)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(filepath.Join(fwDir, "dev.json"), data, 0o600)
}

func removeDevJSON(projectDir string) {
	if projectDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(projectDir, ".fw", "dev.json"))
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".fw-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			_ = os.Remove(path)
			if err2 := os.Rename(tmpName, path); err2 == nil {
				cleanup = false
				return nil
			}
		}
		return err
	}
	cleanup = false
	return nil
}
