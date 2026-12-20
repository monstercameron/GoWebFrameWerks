package main

import "testing"

// TestBugfixIssue60DevFlags covers #60: fw dev accepts an explicit --preview
// address, and rejects a --preview with no address or an unknown flag.
func TestBugfixIssue60DevFlags(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		wantParity  bool
		wantPreview string
		wantErr     bool
	}{
		{name: "no flags", args: nil},
		{name: "prod parity", args: []string{"--prod-parity"}, wantParity: true},
		{name: "preview separate value", args: []string{"--preview", "0.0.0.0:3001"}, wantPreview: "0.0.0.0:3001"},
		{name: "preview equals value", args: []string{"--preview=0.0.0.0:3001", "--prod-parity"}, wantParity: true, wantPreview: "0.0.0.0:3001"},
		{name: "preview without value", args: []string{"--preview"}, wantErr: true},
		{name: "preview empty equals value", args: []string{"--preview="}, wantErr: true},
		{name: "preview followed by flag", args: []string{"--preview", "--prod-parity"}, wantErr: true},
		{name: "unknown flag", args: []string{"--bogus"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, errMsg := parseDevFlags(tc.args)
			if gotErr := errMsg != ""; gotErr != tc.wantErr {
				t.Fatalf("parseDevFlags(%q) errMsg = %q, want error %v", tc.args, errMsg, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if got.prodParity != tc.wantParity || got.previewAddr != tc.wantPreview {
				t.Fatalf("parseDevFlags(%q) = %+v, want prodParity=%v previewAddr=%q", tc.args, got, tc.wantParity, tc.wantPreview)
			}
		})
	}
}
