package i18n

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

type bundleContextKey struct{}

// Arg represents a named interpolation parameter for message templates.
type Arg struct {
	Key   string
	Value string
}

// Str creates a string interpolation argument.
func Str(k, v string) Arg {
	return Arg{Key: k, Value: v}
}

// Int creates an integer interpolation argument without fmt.
func Int(k string, v int) Arg {
	return Arg{Key: k, Value: strconv.Itoa(v)}
}

// Float creates a floating-point interpolation argument with fixed precision
// without fmt.
func Float(k string, v float64, prec int) Arg {
	return Arg{Key: k, Value: strconv.FormatFloat(v, 'f', prec, 64)}
}

// PluralForms holds CLDR plural category templates for a single message key.
type PluralForms struct {
	Zero  string
	One   string
	Two   string
	Few   string
	Many  string
	Other string
}

func (p PluralForms) selectForm(cat intl.PluralCategory) (string, bool) {
	switch cat {
	case intl.PluralZero:
		if p.Zero != "" {
			return p.Zero, true
		}
	case intl.PluralOne:
		if p.One != "" {
			return p.One, true
		}
	case intl.PluralTwo:
		if p.Two != "" {
			return p.Two, true
		}
	case intl.PluralFew:
		if p.Few != "" {
			return p.Few, true
		}
	case intl.PluralMany:
		if p.Many != "" {
			return p.Many, true
		}
	}
	if p.Other != "" {
		return p.Other, true
	}
	return "", false
}

// Catalog groups message, plural, select, and ordinal templates for a single locale.
type Catalog struct {
	Messages map[string]string
	Plurals  map[string]PluralForms
	Selects  map[string]map[string]string
	Ordinals map[string]PluralForms
}

// Bundle is a thread-safe multi-locale message, plural, select, and ordinal catalog.
type Bundle struct {
	mu            sync.RWMutex
	defaultLocale string
	messages      map[string]map[string]string
	plurals       map[string]map[string]PluralForms
	selects       map[string]map[string]map[string]string
	ordinals      map[string]map[string]PluralForms
}

// NewBundle creates a Bundle with the given fallback defaultLocale (defaulting
// to "en" when empty).
func NewBundle(defaultLocale string) *Bundle {
	norm := normalizeTag(defaultLocale)
	if norm == "" {
		norm = "en"
	}
	return &Bundle{
		defaultLocale: norm,
		messages:      make(map[string]map[string]string),
		plurals:       make(map[string]map[string]PluralForms),
		selects:       make(map[string]map[string]map[string]string),
		ordinals:      make(map[string]map[string]PluralForms),
	}
}

// AddMessages registers or updates flat message templates for locale.
func (b *Bundle) AddMessages(locale string, msgs map[string]string) {
	if b == nil || len(msgs) == 0 {
		return
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.addMessagesLocked(norm, msgs)
}

func (b *Bundle) addMessagesLocked(norm string, msgs map[string]string) {
	dst, ok := b.messages[norm]
	if !ok {
		dst = make(map[string]string, len(msgs))
		b.messages[norm] = dst
	}
	for k, v := range msgs {
		dst[k] = v
	}
}

// AddPlurals registers or updates CLDR plural templates for locale.
func (b *Bundle) AddPlurals(locale string, plurals map[string]PluralForms) {
	if b == nil || len(plurals) == 0 {
		return
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.addPluralsLocked(norm, plurals)
}

func (b *Bundle) addPluralsLocked(norm string, plurals map[string]PluralForms) {
	dst, ok := b.plurals[norm]
	if !ok {
		dst = make(map[string]PluralForms, len(plurals))
		b.plurals[norm] = dst
	}
	for k, v := range plurals {
		dst[k] = v
	}
}

// AddSelects registers or updates select templates for locale.
func (b *Bundle) AddSelects(locale string, selects map[string]map[string]string) {
	if b == nil || len(selects) == 0 {
		return
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.addSelectsLocked(norm, selects)
}

func (b *Bundle) addSelectsLocked(norm string, selects map[string]map[string]string) {
	dst, ok := b.selects[norm]
	if !ok {
		dst = make(map[string]map[string]string, len(selects))
		b.selects[norm] = dst
	}
	for k, forms := range selects {
		if len(forms) == 0 {
			continue
		}
		inner, exists := dst[k]
		if !exists {
			inner = make(map[string]string, len(forms))
			dst[k] = inner
		}
		for sel, tmpl := range forms {
			inner[sel] = tmpl
		}
	}
}

// AddOrdinals registers or updates CLDR ordinal plural templates for locale.
func (b *Bundle) AddOrdinals(locale string, ordinals map[string]PluralForms) {
	if b == nil || len(ordinals) == 0 {
		return
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.addOrdinalsLocked(norm, ordinals)
}

func (b *Bundle) addOrdinalsLocked(norm string, ordinals map[string]PluralForms) {
	dst, ok := b.ordinals[norm]
	if !ok {
		dst = make(map[string]PluralForms, len(ordinals))
		b.ordinals[norm] = dst
	}
	for k, v := range ordinals {
		dst[k] = v
	}
}

// AddCatalog registers messages, plurals, selects, and ordinals from cat for locale.
func (b *Bundle) AddCatalog(locale string, cat Catalog) {
	if b == nil {
		return
	}
	norm := normalizeTag(locale)
	if norm == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(cat.Messages) > 0 {
		b.addMessagesLocked(norm, cat.Messages)
	}
	if len(cat.Plurals) > 0 {
		b.addPluralsLocked(norm, cat.Plurals)
	}
	if len(cat.Selects) > 0 {
		b.addSelectsLocked(norm, cat.Selects)
	}
	if len(cat.Ordinals) > 0 {
		b.addOrdinalsLocked(norm, cat.Ordinals)
	}
}

// WithBundle binds b onto ctx so translation helpers can resolve messages.
func WithBundle(ctx context.Context, b *Bundle) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, bundleContextKey{}, b)
}

// BundleFromContext returns the Bundle bound on ctx, if any.
func BundleFromContext(ctx context.Context) (*Bundle, bool) {
	if ctx == nil {
		return nil, false
	}
	b, ok := ctx.Value(bundleContextKey{}).(*Bundle)
	return b, ok && b != nil
}

// MissingKeys returns a sorted slice of message and plural keys present in
// the bundle's defaultLocale that are missing from locale.
func (b *Bundle) MissingKeys(locale string) []string {
	if b == nil {
		return nil
	}
	norm := normalizeTag(locale)

	b.mu.RLock()
	defer b.mu.RUnlock()

	if norm == b.defaultLocale {
		return nil
	}

	defMsgs := b.messages[b.defaultLocale]
	defPlurals := b.plurals[b.defaultLocale]
	defSelects := b.selects[b.defaultLocale]
	defOrdinals := b.ordinals[b.defaultLocale]
	if len(defMsgs) == 0 && len(defPlurals) == 0 && len(defSelects) == 0 && len(defOrdinals) == 0 {
		return nil
	}

	locMsgs := b.messages[norm]
	locPlurals := b.plurals[norm]
	locSelects := b.selects[norm]
	locOrdinals := b.ordinals[norm]

	var missing []string
	var seen map[string]struct{}

	for k := range defMsgs {
		if _, ok := locMsgs[k]; !ok {
			if seen == nil {
				seen = make(map[string]struct{})
			}
			seen[k] = struct{}{}
			missing = append(missing, k)
		}
	}
	for k := range defPlurals {
		if _, ok := locPlurals[k]; !ok {
			if _, dup := seen[k]; !dup {
				if seen == nil {
					seen = make(map[string]struct{})
				}
				seen[k] = struct{}{}
				missing = append(missing, k)
			}
		}
	}
	for k := range defSelects {
		if _, ok := locSelects[k]; !ok {
			if _, dup := seen[k]; !dup {
				if seen == nil {
					seen = make(map[string]struct{})
				}
				seen[k] = struct{}{}
				missing = append(missing, k)
			}
		}
	}
	for k := range defOrdinals {
		if _, ok := locOrdinals[k]; !ok {
			if _, dup := seen[k]; !dup {
				if seen == nil {
					seen = make(map[string]struct{})
				}
				seen[k] = struct{}{}
				missing = append(missing, k)
			}
		}
	}

	slices.Sort(missing)
	return missing
}

// hasOwnMessage reports whether locale or one of its parents holds key, without
// the default-locale fallback that lookupMessage adds.
func (b *Bundle) hasOwnMessage(locale, key string) bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for tag := normalizeTag(locale); tag != ""; tag = parentTag(tag) {
		if msgs := b.messages[tag]; msgs != nil {
			if _, ok := msgs[key]; ok {
				return true
			}
		}
	}
	return false
}

func (b *Bundle) lookupMessage(locale, key string) (string, string, bool) {
	if b == nil {
		return "", "", false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()

	for tag := normalizeTag(locale); tag != ""; tag = parentTag(tag) {
		if msgs := b.messages[tag]; msgs != nil {
			if v, ok := msgs[key]; ok {
				return v, tag, true
			}
		}
	}

	for tag := b.defaultLocale; tag != ""; tag = parentTag(tag) {
		if msgs := b.messages[tag]; msgs != nil {
			if v, ok := msgs[key]; ok {
				return v, tag, true
			}
		}
	}
	return "", "", false
}

func (b *Bundle) lookupPlural(locale, key string) (PluralForms, string, bool) {
	if b == nil {
		return PluralForms{}, "", false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()

	for tag := normalizeTag(locale); tag != ""; tag = parentTag(tag) {
		if plurals := b.plurals[tag]; plurals != nil {
			if pf, ok := plurals[key]; ok {
				return pf, tag, true
			}
		}
	}

	for tag := b.defaultLocale; tag != ""; tag = parentTag(tag) {
		if plurals := b.plurals[tag]; plurals != nil {
			if pf, ok := plurals[key]; ok {
				return pf, tag, true
			}
		}
	}
	return PluralForms{}, "", false
}

func (b *Bundle) selectTemplate(locale, key, selector string) (string, string, bool) {
	if b == nil {
		return "", "", false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()

	for tag := normalizeTag(locale); tag != ""; tag = parentTag(tag) {
		if selects := b.selects[tag]; selects != nil {
			if forms := selects[key]; forms != nil {
				if v, ok := forms[selector]; ok {
					return v, tag, true
				}
				if v, ok := forms["other"]; ok {
					return v, tag, true
				}
			}
		}
	}

	for tag := b.defaultLocale; tag != ""; tag = parentTag(tag) {
		if selects := b.selects[tag]; selects != nil {
			if forms := selects[key]; forms != nil {
				if v, ok := forms[selector]; ok {
					return v, tag, true
				}
				if v, ok := forms["other"]; ok {
					return v, tag, true
				}
			}
		}
	}
	return "", "", false
}

func (b *Bundle) lookupOrdinal(locale, key string) (PluralForms, string, bool) {
	if b == nil {
		return PluralForms{}, "", false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()

	for tag := normalizeTag(locale); tag != ""; tag = parentTag(tag) {
		if ordinals := b.ordinals[tag]; ordinals != nil {
			if pf, ok := ordinals[key]; ok {
				return pf, tag, true
			}
		}
	}

	for tag := b.defaultLocale; tag != ""; tag = parentTag(tag) {
		if ordinals := b.ordinals[tag]; ordinals != nil {
			if pf, ok := ordinals[key]; ok {
				return pf, tag, true
			}
		}
	}
	return PluralForms{}, "", false
}

func parentTag(tag string) string {
	idx := strings.LastIndexByte(tag, '-')
	if idx <= 0 {
		return ""
	}
	return tag[:idx]
}

// T resolves key for the current untracked locale on ctx and interpolates args.
func T(ctx context.Context, key string, args ...Arg) string {
	return resolveMessage(ctx, Locale(ctx)(rx.Untracked()), key, args)
}

// BindT returns a reactive getter that resolves key for the current locale on
// ctx and re-evaluates whenever SetLocale updates it.
func BindT(ctx context.Context, key string, args ...Arg) rx.Getter[string] {
	return func(t *rx.Track) string {
		return resolveMessage(ctx, Locale(ctx)(t), key, args)
	}
}

func resolveMessage(ctx context.Context, locale, key string, args []Arg) string {
	tmpl := key
	ruleLocale := locale
	if b, ok := BundleFromContext(ctx); ok {
		if resolved, matchedLoc, found := b.lookupMessage(locale, key); found {
			tmpl = resolved
			ruleLocale = matchedLoc
		} else if devhook.Enabled {
			diagnosePluralKey(b, locale, key)
		}
		if devhook.Enabled {
			diagnoseUntranslated(b, locale, key)
		}
	}
	return formatMessage(ruleLocale, locale, tmpl, args, Arg{}, false)
}

// diagnoseUntranslated warns in a dev build when T shows a key that has no
// message of its own in locale: the default locale's text or the bare key is
// shown instead. The warning is a Warn line, which the dev server collects from
// the console, so fw_matrix's text check reports it per locale. Plural keys are
// left to diagnosePluralKey. The check is compiled out of production builds.
func diagnoseUntranslated(b *Bundle, locale, key string) {
	if b == nil || locale == "" || b.hasOwnMessage(locale, key) {
		return
	}
	if _, _, ok := b.lookupPlural(locale, key); ok {
		return
	}
	devhook.Warn("i18n: untranslated key " + key + " in locale " + locale)
}

// diagnosePluralKey reports a T call on a key that only holds a plural table.
// T returns the key unchanged, so a dev build records a causal warning that
// names the correct call. The check is compiled out of production builds.
func diagnosePluralKey(b *Bundle, locale, key string) {
	if _, _, ok := b.lookupPlural(locale, key); !ok {
		return
	}
	msg := "i18n.T called on plural key " + key + "; read it with i18n.Plural(ctx, key, count)"
	devhook.RecordCausal(devhook.CausalEvent{Kind: "warning", Target: key, Detail: msg})
	println("[fw] " + msg)
}

// Plural resolves a CLDR pluralized message key for count using the current
// untracked locale on ctx, auto-injecting {count} if not explicitly provided.
// The key is looked up in the bundle's plural tables first. When none holds it,
// the CLDR-suffixed message keys key.<category> and key.other are used, so a
// catalog can keep plurals as flat messages such as "commits.one" and
// "commits.other".
func Plural(ctx context.Context, key string, count float64, args ...Arg) string {
	return resolvePlural(ctx, Locale(ctx)(rx.Untracked()), key, count, args)
}

// BindPlural returns a reactive getter that resolves a CLDR pluralized message
// key as either the locale or count getter changes.
func BindPlural(ctx context.Context, key string, count rx.Getter[float64], args ...Arg) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var c float64
		if count != nil {
			c = count(t)
		}
		return resolvePlural(ctx, loc, key, c, args)
	}
}

func resolvePlural(ctx context.Context, locale, key string, count float64, args []Arg) string {
	tmpl := key
	ruleLocale := locale
	if b, ok := BundleFromContext(ctx); ok {
		if pf, matchedLoc, found := b.lookupPlural(locale, key); found {
			ruleLocale = matchedLoc
			cat := intl.PluralRule(matchedLoc, count)
			if form, hasForm := pf.selectForm(cat); hasForm {
				tmpl = form
			}
		} else if msg, matchedLoc, found := b.lookupSuffixed(locale, key, count); found {
			ruleLocale = matchedLoc
			tmpl = msg
		}
	}
	var extra Arg
	injectCount := !hasArg(args, "count")
	if injectCount {
		extra = Arg{
			Key:   "count",
			Value: intl.FormatNumber(locale, count, intl.NumberOptions{}),
		}
	}
	return formatMessage(ruleLocale, locale, tmpl, args, extra, injectCount)
}

// Select resolves a select message key for selector using the current untracked
// locale on ctx, falling back to the "other" branch when selector is absent.
func Select(ctx context.Context, key, selector string, args ...Arg) string {
	return resolveSelect(ctx, Locale(ctx)(rx.Untracked()), key, selector, args)
}

// BindSelect returns a reactive getter that resolves a select message key as
// either the locale or selector getter changes.
func BindSelect(ctx context.Context, key string, selector rx.Getter[string], args ...Arg) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var sel string
		if selector != nil {
			sel = selector(t)
		}
		return resolveSelect(ctx, loc, key, sel, args)
	}
}

func resolveSelect(ctx context.Context, locale, key, selector string, args []Arg) string {
	tmpl := key
	ruleLocale := locale
	if b, ok := BundleFromContext(ctx); ok {
		if resolved, matchedLoc, found := b.selectTemplate(locale, key, selector); found {
			tmpl = resolved
			ruleLocale = matchedLoc
		}
	}
	return formatMessage(ruleLocale, locale, tmpl, args, Arg{}, false)
}

// Ordinal resolves a CLDR ordinal pluralized message key for n using the
// current untracked locale on ctx, auto-injecting {n} if not explicitly provided.
func Ordinal(ctx context.Context, key string, n float64, args ...Arg) string {
	return resolveOrdinal(ctx, Locale(ctx)(rx.Untracked()), key, n, args)
}

// BindOrdinal returns a reactive getter that resolves a CLDR ordinal pluralized
// message key as either the locale or n getter changes.
func BindOrdinal(ctx context.Context, key string, n rx.Getter[float64], args ...Arg) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var val float64
		if n != nil {
			val = n(t)
		}
		return resolveOrdinal(ctx, loc, key, val, args)
	}
}

func resolveOrdinal(ctx context.Context, locale, key string, n float64, args []Arg) string {
	tmpl := key
	ruleLocale := locale
	if b, ok := BundleFromContext(ctx); ok {
		if pf, matchedLoc, found := b.lookupOrdinal(locale, key); found {
			ruleLocale = matchedLoc
			cat := intl.OrdinalRule(matchedLoc, n)
			if form, hasForm := pf.selectForm(cat); hasForm {
				tmpl = form
			}
		}
	}
	var extra Arg
	injectN := !hasArg(args, "n")
	if injectN {
		extra = Arg{
			Key:   "n",
			Value: intl.FormatNumber(locale, n, intl.NumberOptions{}),
		}
	}
	return formatMessage(ruleLocale, locale, tmpl, args, extra, injectN)
}

func hasArg(args []Arg, key string) bool {
	for _, a := range args {
		if a.Key == key {
			return true
		}
	}
	return false
}

func findArg(args []Arg, extra Arg, hasExtra bool, key string) (string, bool) {
	for _, a := range args {
		if a.Key == key {
			return a.Value, true
		}
	}
	if hasExtra && extra.Key == key {
		return extra.Value, true
	}
	return "", false
}

// FormatNumber formats v for the current untracked locale on ctx.
func FormatNumber(ctx context.Context, v float64, opts intl.NumberOptions) string {
	return intl.FormatNumber(Locale(ctx)(rx.Untracked()), v, opts)
}

// BindNumber returns a reactive getter formatting v for the current locale on ctx.
func BindNumber(ctx context.Context, v rx.Getter[float64], opts intl.NumberOptions) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var val float64
		if v != nil {
			val = v(t)
		}
		return intl.FormatNumber(loc, val, opts)
	}
}

// FormatCurrency formats v in currency for the current untracked locale on ctx.
func FormatCurrency(ctx context.Context, currency string, v float64) string {
	return intl.FormatCurrency(Locale(ctx)(rx.Untracked()), currency, v)
}

// BindCurrency returns a reactive getter formatting v in currency for the
// current locale on ctx.
func BindCurrency(ctx context.Context, currency string, v rx.Getter[float64]) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var val float64
		if v != nil {
			val = v(t)
		}
		return intl.FormatCurrency(loc, currency, val)
	}
}

// FormatDateTime formats tm for the current untracked locale on ctx.
func FormatDateTime(ctx context.Context, tm time.Time, opts intl.DateTimeOptions) string {
	return intl.FormatDateTime(Locale(ctx)(rx.Untracked()), tm, opts)
}

// BindDateTime returns a reactive getter formatting tm for the current locale on ctx.
func BindDateTime(ctx context.Context, tm rx.Getter[time.Time], opts intl.DateTimeOptions) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var val time.Time
		if tm != nil {
			val = tm(t)
		}
		return intl.FormatDateTime(loc, val, opts)
	}
}

// FormatRelativeTime formats a relative time value and unit for the current
// untracked locale on ctx.
func FormatRelativeTime(ctx context.Context, v float64, unit intl.RelativeTimeUnit) string {
	return intl.FormatRelativeTime(Locale(ctx)(rx.Untracked()), v, unit)
}

// BindRelativeTime returns a reactive getter formatting a relative time value
// and unit for the current locale on ctx.
func BindRelativeTime(ctx context.Context, v rx.Getter[float64], unit intl.RelativeTimeUnit) rx.Getter[string] {
	return func(t *rx.Track) string {
		loc := Locale(ctx)(t)
		var val float64
		if v != nil {
			val = v(t)
		}
		return intl.FormatRelativeTime(loc, val, unit)
	}
}

// BindDir returns a reactive getter returning "rtl" or "ltr" as the locale on
// ctx changes.
func BindDir(ctx context.Context) rx.Getter[string] {
	return func(t *rx.Track) string {
		return Dir(Locale(ctx)(t))
	}
}
