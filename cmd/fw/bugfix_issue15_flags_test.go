package main

import (
	"reflect"
	"testing"
)

// TestBugfixIssue15TrailingConfigFlag covers #15 item 12: a --config with no
// value is an error, and a valid --config is consumed as a global flag.
func TestBugfixIssue15TrailingConfigFlag(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantConfig string
		wantRest   []string
		wantErr    bool
	}{
		{name: "trailing config", args: []string{"check", "--config"}, wantErr: true},
		{name: "config with value", args: []string{"--config", "fw.json", "check"}, wantConfig: "fw.json", wantRest: []string{"check"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, configPath, rest, errMsg := extractGlobalFlags(tc.args)
			if gotErr := errMsg != ""; gotErr != tc.wantErr {
				t.Fatalf("errMsg %q, want error %v", errMsg, tc.wantErr)
			}
			if configPath != tc.wantConfig {
				t.Fatalf("configPath got %q, want %q", configPath, tc.wantConfig)
			}
			if !tc.wantErr && !reflect.DeepEqual(rest, tc.wantRest) {
				t.Fatalf("rest got %q, want %q", rest, tc.wantRest)
			}
		})
	}
}
