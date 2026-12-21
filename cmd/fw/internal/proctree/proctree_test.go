package proctree

import (
	"testing"
	"testing/synctest"
	"time"
)

// fakeTree stays alive until it has been killed survives times.
type fakeTree struct{ survives, kills int }

func (f *fakeTree) Kill()       { f.kills++ }
func (f *fakeTree) Alive() bool { return f.kills <= f.survives }

func TestReap(t *testing.T) {
	tests := []struct {
		name     string
		survives int
		wantErr  bool
	}{
		{"nothing left to wait for", 0, false},
		{"processes take a while to exit", 20, false},
		{"a process never exits", 1 << 30, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tree := &fakeTree{survives: tc.survives}
				err := reap(tree, time.Second)
				if (err != nil) != tc.wantErr {
					t.Fatalf("got error %v, want error %v", err, tc.wantErr)
				}
				if !tc.wantErr && tree.kills != tc.survives+1 {
					t.Errorf("got %d kills, want %d", tree.kills, tc.survives+1)
				}
			})
		})
	}
}
