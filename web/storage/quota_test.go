package storage_test

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

type mockQuotaProvider struct {
	est          storage.StorageEstimate
	estErr       error
	persistGrant bool
	persistErr   error
	persisted    bool
	persistedErr error
}

func (m *mockQuotaProvider) Estimate(_ context.Context) (storage.StorageEstimate, error) {
	return m.est, m.estErr
}

func (m *mockQuotaProvider) Persist(_ context.Context) (bool, error) {
	if m.persistErr != nil {
		return false, m.persistErr
	}
	if m.persistGrant {
		m.persisted = true
	}
	return m.persistGrant, nil
}

func (m *mockQuotaProvider) Persisted(_ context.Context) (bool, error) {
	return m.persisted, m.persistedErr
}

func TestQuotaStorageEstimateMath(t *testing.T) {
	cases := []struct {
		name        string
		est         storage.StorageEstimate
		wantPercent float64
		near08      bool
		near80      bool
		near09      bool
		near90      bool
	}{
		{
			name:        "unsupported",
			est:         storage.StorageEstimate{Usage: 90, Quota: 100, Supported: false},
			wantPercent: 0,
			near08:      false,
			near80:      false,
			near09:      false,
			near90:      false,
		},
		{
			name:        "zero_quota",
			est:         storage.StorageEstimate{Usage: 50, Quota: 0, Supported: true},
			wantPercent: 0,
			near08:      false,
			near80:      false,
			near09:      false,
			near90:      false,
		},
		{
			name:        "negative_usage",
			est:         storage.StorageEstimate{Usage: -10, Quota: 100, Supported: true},
			wantPercent: 0,
			near08:      false,
			near80:      false,
			near09:      false,
			near90:      false,
		},
		{
			name:        "half_used",
			est:         storage.StorageEstimate{Usage: 500, Quota: 1000, Supported: true},
			wantPercent: 50,
			near08:      false,
			near80:      false,
			near09:      false,
			near90:      false,
		},
		{
			name:        "at_80_percent",
			est:         storage.StorageEstimate{Usage: 800, Quota: 1000, Supported: true},
			wantPercent: 80,
			near08:      true,
			near80:      true,
			near09:      false,
			near90:      false,
		},
		{
			name:        "at_95_percent",
			est:         storage.StorageEstimate{Usage: 950, Quota: 1000, Supported: true},
			wantPercent: 95,
			near08:      true,
			near80:      true,
			near09:      true,
			near90:      true,
		},
		{
			name:        "multi_gigabyte_quota",
			est:         storage.StorageEstimate{Usage: 4 * 1024 * 1024 * 1024, Quota: 10 * 1024 * 1024 * 1024, Supported: true},
			wantPercent: 40,
			near08:      false,
			near80:      false,
			near09:      false,
			near90:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.est.PercentUsed(); math.Abs(got-tc.wantPercent) > 1e-9 {
				t.Errorf("PercentUsed: got %v, want %v", got, tc.wantPercent)
			}
			if got := tc.est.NearQuota(0.8); got != tc.near08 {
				t.Errorf("NearQuota(0.8): got %v, want %v", got, tc.near08)
			}
			if got := tc.est.NearQuota(80); got != tc.near80 {
				t.Errorf("NearQuota(80): got %v, want %v", got, tc.near80)
			}
			if got := tc.est.NearQuota(0.9); got != tc.near09 {
				t.Errorf("NearQuota(0.9): got %v, want %v", got, tc.near09)
			}
			if got := tc.est.NearQuota(90); got != tc.near90 {
				t.Errorf("NearQuota(90): got %v, want %v", got, tc.near90)
			}
			if tc.est.NearQuota(0) {
				t.Errorf("NearQuota(0): got true, want false")
			}
			if tc.est.NearQuota(-0.5) {
				t.Errorf("NearQuota(-0.5): got true, want false")
			}
		})
	}
}

func TestEstimateAndPersistNativeDefaults(t *testing.T) {
	ctx := context.Background()

	est, err := storage.Estimate(ctx)
	if err != nil {
		t.Fatalf("Estimate: got %v, want nil", err)
	}
	if est.Supported || est.Usage != 0 || est.Quota != 0 {
		t.Fatalf("Estimate default: got %+v, want Supported=false", est)
	}

	persisted, err := storage.Persisted(ctx)
	if err != nil || persisted {
		t.Fatalf("Persisted default: got (%v, %v), want (false, nil)", persisted, err)
	}

	granted, err := storage.Persist(ctx)
	if err != nil || granted {
		t.Fatalf("Persist default: got (%v, %v), want (false, nil)", granted, err)
	}
}

func TestEstimateAndPersistWithProvider(t *testing.T) {
	mock := &mockQuotaProvider{
		est:          storage.StorageEstimate{Usage: 850, Quota: 1000, Supported: true},
		persistGrant: true,
	}
	ctx := storage.WithQuotaProvider(context.Background(), mock)

	est, err := storage.Estimate(ctx)
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if !est.Supported || est.Usage != 850 || est.Quota != 1000 || !est.NearQuota(0.85) {
		t.Fatalf("Estimate mismatch: %+v", est)
	}

	ok, err := storage.Persisted(ctx)
	if err != nil || ok {
		t.Fatalf("Persisted before Persist: got (%v, %v), want (false, nil)", ok, err)
	}

	granted, err := storage.Persist(ctx)
	if err != nil || !granted {
		t.Fatalf("Persist: got (%v, %v), want (true, nil)", granted, err)
	}

	ok, err = storage.Persisted(ctx)
	if err != nil || !ok {
		t.Fatalf("Persisted after Persist: got (%v, %v), want (true, nil)", ok, err)
	}

	// Error propagation from provider.
	mock.estErr = storage.ErrSecurity
	if _, err := storage.Estimate(ctx); !errors.Is(err, storage.ErrSecurity) {
		t.Fatalf("Estimate error: got %v, want ErrSecurity", err)
	}

	// Cancelled context short-circuits before calling provider.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := storage.Estimate(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Estimate cancelled: got %v, want context.Canceled", err)
	}
	if _, err := storage.Persist(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Persist cancelled: got %v, want context.Canceled", err)
	}
	if _, err := storage.Persisted(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Persisted cancelled: got %v, want context.Canceled", err)
	}
}
