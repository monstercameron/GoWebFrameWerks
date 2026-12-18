package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestNormalizeIPKeyAndIPv6Grouping(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"ipv4_with_port", "203.0.113.5:54321", "203.0.113.5"},
		{"ipv4_bare", "198.51.100.7", "198.51.100.7"},
		{"ipv4_mapped_ipv6_with_port", "[::ffff:203.0.113.5]:8080", "203.0.113.5"},
		{"ipv4_mapped_ipv6_bare", "::ffff:203.0.113.5", "203.0.113.5"},
		{"ipv6_with_port_1", "[2001:db8:1:2::1]:12345", "2001:db8:1:2::/64"},
		{"ipv6_with_port_2", "[2001:db8:1:2:abcd:ef01:2345:6789]:54321", "2001:db8:1:2::/64"},
		{"ipv6_bare", "2001:db8:1:2::dead:beef", "2001:db8:1:2::/64"},
		{"ipv6_brackets_no_port", "[2001:db8:1:2::42]", "2001:db8:1:2::/64"},
		{"ipv6_different_64", "[2001:db8:1:3::1]:8080", "2001:db8:1:3::/64"},
		{"ipv6_zone_stripped", "fe80::1%eth0", "fe80::/64"},
		{"empty", "", ""},
		{"non_ip_host", "unix-socket", "unix-socket"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeIPKey(tc.raw); got != tc.want {
				t.Fatalf("NormalizeIPKey(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestIPv6Slash64SharesSingleBucket(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	lim := New(Config{RatePerSec: 1, Burst: 2, MaxKeys: 100})

	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "[2001:db8:abcd:1::1]:1000"
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "[2001:db8:abcd:1:9999:8888:7777:6666]:2000"
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "[2001:db8:abcd:1::ffff]:3000"
	reqOther := httptest.NewRequest(http.MethodGet, "/", nil)
	reqOther.RemoteAddr = "[2001:db8:abcd:2::1]:4000"

	k1 := ClientIPKey(req1)
	k2 := ClientIPKey(req2)
	k3 := ClientIPKey(req3)
	kOther := ClientIPKey(reqOther)

	if k1 != "2001:db8:abcd:1::/64" || k1 != k2 || k2 != k3 {
		t.Fatalf("expected same /64 key, got k1=%q k2=%q k3=%q", k1, k2, k3)
	}
	if kOther == k1 {
		t.Fatalf("different /64 should have distinct key, got %q", kOther)
	}

	if ok, _ := lim.AllowAt(k1, now); !ok {
		t.Fatal("req1 should be allowed")
	}
	if ok, _ := lim.AllowAt(k2, now); !ok {
		t.Fatal("req2 should be allowed (burst=2)")
	}
	if ok, _ := lim.AllowAt(k3, now); ok {
		t.Fatal("req3 from same IPv6 /64 must be rate-limited")
	}
	if ok, _ := lim.AllowAt(kOther, now); !ok {
		t.Fatal("reqOther from different IPv6 /64 should be allowed")
	}
}

func TestTrustedProxyKeyFunc(t *testing.T) {
	keyFn := TrustedProxyKeyFunc("10.0.0.0/8", "127.0.0.1", "fd00::/8")

	t.Run("untrusted_peer_ignores_spoofed_xff", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "203.0.113.50:4444"
		req.Header.Set("X-Forwarded-For", "198.51.100.1, 10.0.0.2")
		if got := keyFn(req); got != "203.0.113.50" {
			t.Fatalf("got %q, want %q (spoofed XFF from untrusted peer must be ignored)", got, "203.0.113.50")
		}
	})

	t.Run("trusted_proxy_extracts_rightmost_untrusted_client_not_spoofed_leftmost", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.5:9000"
		// Attacker injected 1.1.1.1 on the left; edge proxy saw real client 198.51.100.77,
		// then forwarded through internal proxy 10.0.0.2 -> 10.0.0.5.
		req.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.77, 10.0.0.2")
		if got := keyFn(req); got != "198.51.100.77" {
			t.Fatalf("got %q, want %q", got, "198.51.100.77")
		}
	})

	t.Run("trusted_proxy_multiple_xff_headers_and_ipv6_normalization", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "[fd00::1]:8080"
		req.Header.Add("X-Forwarded-For", "1.2.3.4, 2001:db8:9:8::42")
		req.Header.Add("X-Forwarded-For", "10.1.2.3")
		if got := keyFn(req); got != "2001:db8:9:8::/64" {
			t.Fatalf("got %q, want %q", got, "2001:db8:9:8::/64")
		}
	})

	t.Run("trusted_proxy_without_xff_falls_back_to_peer", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "127.0.0.1:5000"
		if got := keyFn(req); got != "127.0.0.1" {
			t.Fatalf("got %q, want %q", got, "127.0.0.1")
		}
	})

	t.Run("trusted_proxy_all_hops_trusted_uses_leftmost", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.9:5000"
		req.Header.Set("X-Forwarded-For", "10.0.0.1, 10.0.0.2")
		if got := keyFn(req); got != "10.0.0.1" {
			t.Fatalf("got %q, want %q", got, "10.0.0.1")
		}
	})

	t.Run("malformed_hop_stops_walk_fail_closed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.9:5000"
		req.Header.Set("X-Forwarded-For", "1.2.3.4, not-an-ip, 10.0.0.2")
		if got := keyFn(req); got != "10.0.0.2" {
			t.Fatalf("got %q, want %q", got, "10.0.0.2")
		}
	})

	t.Run("no_trusted_cidrs_ignores_xff", func(t *testing.T) {
		noneTrusted := TrustedProxyKeyFunc()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.9:5000"
		req.Header.Set("X-Forwarded-For", "198.51.100.1")
		if got := noneTrusted(req); got != "10.0.0.9" {
			t.Fatalf("got %q, want %q", got, "10.0.0.9")
		}
	})
}

func TestLimiterBurstRefillLRUAndConcurrency(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	lim := New(Config{RatePerSec: 2, Burst: 2, MaxKeys: 3, RetryAfterSec: 4})

	if ok, d := lim.AllowAt("k1", now); !ok || d != 0 {
		t.Fatalf("first allow = (%v, %v), want (true, 0)", ok, d)
	}
	if ok, d := lim.AllowAt("k1", now); !ok || d != 0 {
		t.Fatalf("second allow = (%v, %v), want (true, 0)", ok, d)
	}
	if ok, d := lim.AllowAt("k1", now); ok || d != 4*time.Second {
		t.Fatalf("third allow = (%v, %v), want (false, 4s)", ok, d)
	}
	if got := lim.RetryAfterHeader(dOr(time.Second)); got != "4" {
		t.Fatalf("RetryAfterHeader = %q, want 4", got)
	}

	now = now.Add(500 * time.Millisecond)
	if ok, _ := lim.AllowAt("k1", now); !ok {
		t.Fatal("expected 1 token refilled after 500ms at 2/s")
	}

	// LRU eviction: k1, k2, k3; refresh k1; add k4 -> evicts k2.
	lim.AllowAt("k2", now)
	lim.AllowAt("k3", now)
	lim.AllowAt("k1", now)
	lim.AllowAt("k4", now)
	if lim.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", lim.Len())
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				lim.Allow("k" + strconv.Itoa((id+j)%6))
			}
		}(i)
	}
	wg.Wait()
	if lim.Len() > 3 {
		t.Fatalf("Len() = %d, exceeds MaxKeys=3", lim.Len())
	}
}

func dOr(d time.Duration) time.Duration { return d }
