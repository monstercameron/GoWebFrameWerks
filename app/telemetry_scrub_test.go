package app

import "testing"

func TestScrubTelemetryText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "clean string unchanged",
			in:   "/dashboard/settings?tab=profile&page=2",
			want: "/dashboard/settings?tab=profile&page=2",
		},
		{
			name: "boundary-safe words unchanged",
			in:   "disk_io failed in task-manager barcode=123 decode=true mysecret=ok",
			want: "disk_io failed in task-manager barcode=123 decode=true mysecret=ok",
		},
		{
			name: "query params redacted",
			in:   "/callback?code=oauth123&token=tok_abc&api_key=k999&secret=shh&password=pw1&access_token=at_xyz&keep=yes#frag",
			want: "/callback?code=[REDACTED]&token=[REDACTED]&api_key=[REDACTED]&secret=[REDACTED]&password=[REDACTED]&access_token=[REDACTED]&keep=yes#frag",
		},
		{
			name: "case insensitive query params",
			in:   "fetch https://api.example.com/v1?TOKEN=AbCd&Access_Token=EfGh failed",
			want: "fetch https://api.example.com/v1?TOKEN=[REDACTED]&Access_Token=[REDACTED] failed",
		},
		{
			name: "bearer token redacted",
			in:   "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig rejected",
			want: "Authorization: Bearer [REDACTED] rejected",
		},
		{
			name: "lowercase bearer token redacted",
			in:   `header "bearer my-secret-jwt" invalid`,
			want: `header "bearer [REDACTED]" invalid`,
		},
		{
			name: "api key prefixes redacted",
			in:   "keys sk-proj-abc123 sk_live_def456 AKIAIOSFODNN7EXAMPLE AIzaSyD1234567890 ghp_abcdef123456",
			want: "keys sk-[REDACTED] sk_[REDACTED] AKIA[REDACTED] AIza[REDACTED] ghp_[REDACTED]",
		},
		{
			name: "mixed url and error",
			in:   "GET /auth?token=secret123 failed with Bearer tok999 and sk-live-999",
			want: "GET /auth?token=[REDACTED] failed with Bearer [REDACTED] and sk-[REDACTED]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := scrubTelemetryText(tc.in)
			if got != tc.want {
				t.Fatalf("scrubTelemetryText(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}
