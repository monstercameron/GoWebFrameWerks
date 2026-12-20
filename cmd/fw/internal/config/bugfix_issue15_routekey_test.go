package config

import "testing"

// TestBugfixIssue15RouteBudgetKeyWildcardExact covers #15: the "*" wildcard is
// only valid as the exact key; a padded " *" used to pass the trimmed check.
func TestBugfixIssue15RouteBudgetKeyWildcardExact(t *testing.T) {
	tests := []struct {
		key     string
		wantErr bool
	}{
		{key: "*", wantErr: false},
		{key: " *", wantErr: true},
		{key: "* ", wantErr: true},
		{key: "\t*", wantErr: true},
		{key: "admin", wantErr: false},
	}
	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			if err := ValidateRouteBudgetKey(tc.key); (err != nil) != tc.wantErr {
				t.Fatalf("ValidateRouteBudgetKey(%q) error = %v, want error %v", tc.key, err, tc.wantErr)
			}
		})
	}
}
