//go:build race

package builder

import "github.com/andybalholm/brotli"

// Under the race detector one release build spends over 30s at the best level,
// and this package runs many. Runs without it keep the real level.
func init() { brotliLevel = brotli.BestSpeed }
