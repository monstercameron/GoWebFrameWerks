//go:build !fwdev || production

package rx_test

// allocFwdevExtra adds nothing outside -tags fwdev: the ceilings in
// TestWave2AllocCeilings are the dev or production measurements unchanged.
func allocFwdevExtra(string) float64 { return 0 }
