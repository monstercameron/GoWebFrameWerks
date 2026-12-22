package i18n

import (
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

// MergePlurals returns one plural table holding every entry of sources, so a
// catalog can take plural forms from several places, such as a widget kit and
// the application:
//
//	cat.Plurals = i18n.MergePlurals(kit.Plurals(l), appPlurals)
//
// When a key appears in more than one source, the later source wins and its
// whole PluralForms replaces the earlier one. Categories are not merged across
// sources, because a form taken from one source must not pair with a
// different source's "other". Nil sources are skipped. The result is always a
// new map that shares no storage with the inputs.
func MergePlurals(sources ...map[string]PluralForms) map[string]PluralForms {
	n := 0
	for _, src := range sources {
		n += len(src)
	}
	out := make(map[string]PluralForms, n)
	for _, src := range sources {
		for k, v := range src {
			out[k] = v
		}
	}
	return out
}

// lookupSuffixed resolves a plural key that has no PluralForms table by its
// CLDR-suffixed message keys: key.<category>, then key.other. Each locale in
// the fallback chain is tried for both categories before the next, less
// specific locale, so a Spanish key.other is not overridden by an English
// key.one. The returned category is the one that matched.
func (b *Bundle) lookupSuffixed(locale, key string, count float64) (string, string, bool) {
	if b == nil {
		return "", "", false
	}
	cat := string(intl.PluralRule(locale, count))

	b.mu.RLock()
	defer b.mu.RUnlock()

	for tag := normalizeTag(locale); tag != ""; tag = parentTag(tag) {
		if v, ok := suffixedIn(b.messages[tag], key, cat); ok {
			return v, tag, true
		}
	}
	for tag := b.defaultLocale; tag != ""; tag = parentTag(tag) {
		if v, ok := suffixedIn(b.messages[tag], key, cat); ok {
			return v, tag, true
		}
	}
	return "", "", false
}

// suffixedIn returns key.cat from msgs, or key.other when cat has no entry.
func suffixedIn(msgs map[string]string, key, cat string) (string, bool) {
	if msgs == nil {
		return "", false
	}
	if v, ok := msgs[key+"."+cat]; ok {
		return v, true
	}
	v, ok := msgs[key+".other"]
	return v, ok
}
