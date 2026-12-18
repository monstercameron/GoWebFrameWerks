package router

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func queryStringGetter(ctx context.Context, key string) rx.Getter[string] {
	rc := From(ctx)
	if rc == nil || key == "" {
		return nil
	}
	sig := rc.QuerySignal(key)
	return func(t *rx.Track) string {
		if t == nil {
			t = rx.Untracked()
		}
		if rc.live != nil && !rc.committed.Load() {
			_ = sig.Get(t)
			return rc.Query(key)
		}
		return sig.Get(t)
	}
}

// QueryInt returns a reactive getter that decodes query parameter key as a base-10
// integer, falling back to defaultVal when key is missing, empty, or invalid.
func QueryInt(ctx context.Context, key string, defaultVal int) rx.Getter[int] {
	get := queryStringGetter(ctx, key)
	if get == nil {
		return func(*rx.Track) int { return defaultVal }
	}
	return func(t *rx.Track) int {
		raw := strings.TrimSpace(get(t))
		if raw == "" {
			return defaultVal
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			return defaultVal
		}
		return v
	}
}

// QueryFloat returns a reactive getter that decodes query parameter key as a finite
// float64, falling back to defaultVal when key is missing, empty, NaN, Inf, or invalid.
func QueryFloat(ctx context.Context, key string, defaultVal float64) rx.Getter[float64] {
	get := queryStringGetter(ctx, key)
	if get == nil {
		return func(*rx.Track) float64 { return defaultVal }
	}
	return func(t *rx.Track) float64 {
		raw := strings.TrimSpace(get(t))
		if raw == "" {
			return defaultVal
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return defaultVal
		}
		return v
	}
}

// QueryBool returns a reactive getter that decodes query parameter key as a boolean.
// Truthy values (case-insensitive): "1", "true", "yes", "on".
// Falsy values (case-insensitive): "0", "false", "no", "off".
// Empty or unrecognized values return defaultVal.
func QueryBool(ctx context.Context, key string, defaultVal bool) rx.Getter[bool] {
	get := queryStringGetter(ctx, key)
	if get == nil {
		return func(*rx.Track) bool { return defaultVal }
	}
	return func(t *rx.Track) bool {
		switch strings.ToLower(strings.TrimSpace(get(t))) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		default:
			return defaultVal
		}
	}
}

// QueryEnum returns a reactive getter that validates query parameter key against
// allowed. If the current value matches one of allowed, it is returned; otherwise
// defaultVal is returned.
func QueryEnum(ctx context.Context, key string, defaultVal string, allowed ...string) rx.Getter[string] {
	get := queryStringGetter(ctx, key)
	if get == nil || len(allowed) == 0 {
		return func(*rx.Track) string { return defaultVal }
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, v := range allowed {
		allowedSet[v] = struct{}{}
	}
	return func(t *rx.Track) string {
		raw := get(t)
		if _, ok := allowedSet[raw]; ok {
			return raw
		}
		return defaultVal
	}
}
