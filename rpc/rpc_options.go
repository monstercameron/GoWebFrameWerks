package rpc

import (
	"time"
)

// QueryOption configures a QueryDef.
type QueryOption interface {
	queryOption(*procConfig)
}

// ActionOption configures an ActionDef.
type ActionOption interface {
	actionOption(*procConfig)
}

// StreamOption configures a StreamDef.
type StreamOption interface {
	streamOption(*procConfig)
}

type queryOptFn func(*procConfig)

func (f queryOptFn) queryOption(c *procConfig) { f(c) }

type commonOptFn func(*procConfig)

func (f commonOptFn) queryOption(c *procConfig)  { f(c) }
func (f commonOptFn) actionOption(c *procConfig) { f(c) }
func (f commonOptFn) streamOption(c *procConfig) { f(c) }
func (f commonOptFn) uploadOption(c *procConfig) { f(c) }

// AllowGET enables GET /_fw/rpc/<name> requests for an idempotent Query.
func AllowGET() QueryOption {
	return queryOptFn(func(c *procConfig) {
		c.allowGET = true
		if c.maxGETBytes <= 0 {
			c.maxGETBytes = defaultMaxGETBytes
		}
	})
}

// MaxGETBytes sets the maximum query string byte length allowed for GET queries.
func MaxGETBytes(n int) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if n > 0 {
			c.maxGETBytes = n
		}
	})
}

// PublicCacheable allows GET query responses to use public Cache-Control instead of private.
func PublicCacheable() QueryOption {
	return queryOptFn(func(c *procConfig) { c.publicCacheable = true })
}

// WithStaleTime sets how long a cached query result is considered fresh.
func WithStaleTime(d time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if d >= 0 {
			c.staleTime = d
		}
	})
}

// WithCacheTTL sets how long an unused cached query result is retained (default 5m).
func WithCacheTTL(d time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if d >= 0 {
			c.cacheTTL = d
			c.hasCacheTTL = true
		}
	})
}

// WithSWR enables stale-while-revalidate caching for a Query.
func WithSWR(staleTime, maxAge time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if staleTime >= 0 {
			c.staleTime = staleTime
		}
		if maxAge >= 0 {
			c.cacheTTL = maxAge
			c.hasCacheTTL = true
		}
		c.swr = true
	})
}

// WithRetry configures exponential-backoff with jitter retries on transient
// errors (network, 429, 5xx) for an idempotent Query.
func WithRetry(maxAttempts int, baseDelay time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if maxAttempts > 0 {
			c.retryMaxAttempts = maxAttempts
		}
		if baseDelay > 0 {
			c.retryBaseDelay = baseDelay
		}
	})
}

// WithNoDedup disables in-flight request deduplication for a Query.
func WithNoDedup() QueryOption {
	return queryOptFn(func(c *procConfig) { c.noDedup = true })
}

// WithCodec overrides the default JSON codec for a procedure.
func WithCodec(c Codec) commonOptFn {
	return commonOptFn(func(cfg *procConfig) { cfg.codec = c })
}

// WithTimeout overrides the default 30s server execution timeout for a procedure.
func WithTimeout(d time.Duration) commonOptFn {
	return commonOptFn(func(cfg *procConfig) {
		if d > 0 {
			cfg.timeout = d
		}
	})
}

// WithMaxBodyBytes overrides the default 1 MiB request body limit for a procedure.
// For large binary payloads, prefer UploadProc (multipart streaming without
// base64 JSON inflation) or a custom binary codec via WithCodec.
func WithMaxBodyBytes(n int64) commonOptFn {
	return commonOptFn(func(cfg *procConfig) {
		if n > 0 {
			cfg.maxBodyBytes = n
		}
	})
}
