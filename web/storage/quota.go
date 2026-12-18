package storage

import "context"

// StorageEstimate reports browser storage usage and quota estimates returned by
// navigator.storage.estimate().
type StorageEstimate struct {
	Usage     int64
	Quota     int64
	Supported bool
}

// PercentUsed returns the percentage of quota currently used (in the range
// [0, 100] for normal usage, or >100 if usage exceeds quota). Returns 0 when
// estimation is unsupported, Quota <= 0, or Usage <= 0.
func (e StorageEstimate) PercentUsed() float64 {
	if !e.Supported || e.Quota <= 0 || e.Usage <= 0 {
		return 0
	}
	return (float64(e.Usage) / float64(e.Quota)) * 100
}

// NearQuota reports whether storage usage meets or exceeds threshold.
// Threshold values in (0, 1] are treated as a fraction of quota (e.g. 0.8 for
// 80%); values greater than 1 are treated as a percentage (e.g. 80 for 80%).
// Returns false when estimation is unsupported, Quota <= 0, or threshold <= 0.
func (e StorageEstimate) NearQuota(threshold float64) bool {
	if !e.Supported || e.Quota <= 0 || threshold <= 0 {
		return false
	}
	if threshold <= 1 {
		return float64(e.Usage)/float64(e.Quota) >= threshold
	}
	return e.PercentUsed() >= threshold
}

// QuotaProvider supplies storage quota estimation and persistence state. Attach
// a mock implementation to a context via WithQuotaProvider for deterministic
// native tests.
type QuotaProvider interface {
	Estimate(ctx context.Context) (StorageEstimate, error)
	Persist(ctx context.Context) (bool, error)
	Persisted(ctx context.Context) (bool, error)
}

type quotaProviderCtxKey struct{}

// WithQuotaProvider attaches p to ctx so Estimate, Persist, and Persisted
// delegate to p.
func WithQuotaProvider(ctx context.Context, p QuotaProvider) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, quotaProviderCtxKey{}, p)
}

func quotaProviderFromContext(ctx context.Context) QuotaProvider {
	if ctx == nil {
		return nil
	}
	if p, ok := ctx.Value(quotaProviderCtxKey{}).(QuotaProvider); ok {
		return p
	}
	return nil
}

// Estimate queries the current storage usage and quota estimate via
// navigator.storage.estimate() on js/wasm, or returns StorageEstimate{Supported: false}
// on native builds unless a QuotaProvider is attached to ctx.
func Estimate(ctx context.Context) (StorageEstimate, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return StorageEstimate{}, err
		}
	}
	if p := quotaProviderFromContext(ctx); p != nil {
		return p.Estimate(ctx)
	}
	return estimatePlatform(ctx)
}

// Persist requests persistent storage permission from the browser via
// navigator.storage.persist() on js/wasm, or returns (false, nil) on native
// builds unless a QuotaProvider is attached to ctx.
func Persist(ctx context.Context) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	if p := quotaProviderFromContext(ctx); p != nil {
		return p.Persist(ctx)
	}
	return persistPlatform(ctx)
}

// Persisted reports whether storage for the current origin is persisted via
// navigator.storage.persisted() on js/wasm, or returns (false, nil) on native
// builds unless a QuotaProvider is attached to ctx.
func Persisted(ctx context.Context) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	if p := quotaProviderFromContext(ctx); p != nil {
		return p.Persisted(ctx)
	}
	return persistedPlatform(ctx)
}
