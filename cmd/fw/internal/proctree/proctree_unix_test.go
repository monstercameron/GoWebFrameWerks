//go:build !windows

package proctree

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseStat(t *testing.T) {
	tests := []struct {
		name, stat, state string
		pgrp              int
		ok                bool
	}{
		{"running", "12 (chrome) R 1 12 12 0", "R", 12, true},
		{"zombie", "13 (chrome) Z 12 12 12 0", "Z", 12, true},
		{"name with spaces and parentheses", "14 (a ) R (x)) S 1 7 7 0", "S", 7, true},
		{"no command", "15 S 1 7", "", 0, false},
		{"truncated", "16 (chrome) S 1", "", 0, false},
		{"group is not a number", "17 (chrome) S 1 x", "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state, pgrp, ok := parseStat(tc.stat)
			if state != tc.state || pgrp != tc.pgrp || ok != tc.ok {
				t.Errorf("got %q %d %v, want %q %d %v", state, pgrp, ok, tc.state, tc.pgrp, tc.ok)
			}
		})
	}
}

func TestGroupRuns(t *testing.T) {
	proc := t.TempDir()
	for name, stat := range map[string]string{
		"10":   "10 (chrome) S 1 10 10 0",
		"20":   "20 (chrome) Z 1 20 20 0",
		"self": "30 (chrome) S 1 30 30 0",
	} {
		if err := os.Mkdir(filepath.Join(proc, name), 0o700); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(proc, name, "stat"), []byte(stat), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	tests := []struct {
		name string
		dir  string
		pgid int
		want bool
	}{
		{"a member runs", proc, 10, true},
		{"only a zombie is left", proc, 20, false},
		{"entries that are not processes are ignored", proc, 30, false},
		{"no members", proc, 40, false},
		{"without /proc a member is assumed", filepath.Join(proc, "missing"), 10, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := groupRuns(tc.dir, tc.pgid); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
