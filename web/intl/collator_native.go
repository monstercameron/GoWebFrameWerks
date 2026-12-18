//go:build !js || !wasm

package intl

func comparePlatform(locale, a, b string, opts CollatorOptions) int {
	return compareFallback(locale, a, b, opts)
}

func sortStringsPlatform(locale string, items []string, opts CollatorOptions) {
	sortStringsFallback(locale, items, opts)
}

func formatListPlatform(locale string, items []string, listType ListType, style ListStyle) string {
	return formatListFallback(locale, items, listType, style)
}

func segmentPlatform(locale, text string, g Granularity) []string {
	return segmentFallback(locale, text, g)
}
