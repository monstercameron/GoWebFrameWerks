//go:build !js || !wasm

package i18nhead

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

type bootJSON struct {
	V      int            `json:"v"`
	Build  string         `json:"build"`
	Locale string         `json:"locale"`
	Route  map[string]any `json:"route"`
}

func extractTagAttr(t testing.TB, htmlStr, tag, attr string) (string, bool) {
	t.Helper()
	// Framework-emitted HTML tags and attribute names are lowercase ASCII;
	// avoid strings.ToLower on the whole document because Unicode runes such as
	// U+0130 ('İ') change UTF-8 byte length when lowercased.
	open := "<" + tag
	idx := 0
	for {
		pos := strings.Index(htmlStr[idx:], open)
		if pos < 0 {
			return "", false
		}
		start := idx + pos
		after := start + len(open)
		if after < len(htmlStr) {
			c := htmlStr[after]
			if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '>' && c != '/' {
				idx = after
				continue
			}
		}
		end := strings.IndexByte(htmlStr[start:], '>')
		if end < 0 {
			return "", false
		}
		tagText := htmlStr[start : start+end+1]
		needle := attr + `="`
		attrPos := strings.Index(tagText, needle)
		if attrPos < 0 {
			return "", false
		}
		valStart := attrPos + len(needle)
		valEnd := strings.IndexByte(tagText[valStart:], '"')
		if valEnd < 0 {
			return "", false
		}
		return tagText[valStart : valStart+valEnd], true
	}
}

func extractElementText(t testing.TB, htmlStr, startTag, endTag string) (string, bool) {
	t.Helper()
	pos := strings.Index(htmlStr, startTag)
	if pos < 0 {
		return "", false
	}
	contentStart := pos + len(startTag)
	endPos := strings.Index(htmlStr[contentStart:], endTag)
	if endPos < 0 {
		return "", false
	}
	return htmlStr[contentStart : contentStart+endPos], true
}

func extractBootJSON(t testing.TB, htmlStr string) bootJSON {
	t.Helper()
	raw, ok := extractElementText(t, htmlStr, `<script type="application/json" id="__fw_boot">`, `</script>`)
	if !ok {
		t.Fatalf("missing __fw_boot script in HTML: %s", htmlStr)
	}
	var bp bootJSON
	if err := json.Unmarshal([]byte(raw), &bp); err != nil {
		t.Fatalf("unmarshal __fw_boot JSON failed: %v\nraw: %s", err, raw)
	}
	return bp
}

func extractAllJSONLD(t testing.TB, htmlStr string) []string {
	t.Helper()
	const open = `<script type="application/ld+json" data-fw-head>`
	const closeTag = `</script>`
	var out []string
	idx := 0
	for {
		pos := strings.Index(htmlStr[idx:], open)
		if pos < 0 {
			return out
		}
		start := idx + pos + len(open)
		end := strings.Index(htmlStr[start:], closeTag)
		if end < 0 {
			t.Fatalf("unterminated JSON-LD script in HTML: %s", htmlStr[idx+pos:])
		}
		out = append(out, htmlStr[start:start+end])
		idx = start + end + len(closeTag)
	}
}

func serveGET(handler http.Handler, path string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func newMultiLocaleBundle() *i18n.Bundle {
	b := i18n.NewBundle("en")

	b.AddCatalog("en", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "NorthStar",
			"page.title":   "Dashboard",
			"page.desc":    "English summary for {user}",
			"hero.greet":   "EN_HELLO {user}",
			"nav.shared":   "EN_SHARED",
			"nav.onlyBase": "EN_ONLY_BASE",
			"og.locale":    "en_US",
			"jsonld.label": "EN_SCHEMA",
			"shell.title":  "EN_SHELL_TITLE",
			"icu.invite":   `{role, select, admin {EN_ADMIN {count, plural, =0 {no tasks} one {# task} other {# tasks}}} other {EN_MEMBER {count, plural, one {# item} other {# items}}}}`,
		},
		Plurals: map[string]i18n.PluralForms{
			"inbox.count": {
				One:   "EN {count} message",
				Other: "EN {count} messages",
			},
			"cart.shared": {
				One:   "EN {count} item",
				Other: "EN {count} items",
			},
		},
		Selects: map[string]map[string]string{
			"badge.role": {
				"owner": "EN_OWNER",
				"guest": "EN_GUEST",
				"other": "EN_OTHER_ROLE",
			},
		},
		Ordinals: map[string]i18n.PluralForms{
			"rank.pos": {
				One:   "{n}st",
				Two:   "{n}nd",
				Few:   "{n}rd",
				Other: "{n}th",
			},
		},
	})

	b.AddCatalog("fr", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "EtoileNord",
			"page.title":   "Tableau",
			"page.desc":    "Resume francais pour {user}",
			"hero.greet":   "FR_BONJOUR {user}",
			"nav.shared":   "FR_SHARED",
			"og.locale":    "fr_FR",
			"jsonld.label": "FR_SCHEMA",
			"icu.invite":   `{role, select, admin {FR_ADMIN {count, plural, =0 {aucune tache} one {# tache} other {# taches}}} other {FR_MEMBRE {count, plural, one {# element} other {# elements}}}}`,
		},
		Plurals: map[string]i18n.PluralForms{
			"inbox.count": {
				One:   "FR {count} message",
				Other: "FR {count} messages",
			},
			"cart.shared": {
				One:   "FR {count} article",
				Other: "FR {count} articles",
			},
		},
		Selects: map[string]map[string]string{
			"badge.role": {
				"owner": "FR_PROPRIO",
				"other": "FR_AUTRE",
			},
		},
		Ordinals: map[string]i18n.PluralForms{
			"rank.pos": {
				One:   "{n}er",
				Other: "{n}e",
			},
		},
	})

	b.AddCatalog("fr-CA", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "EtoileCA",
			"page.title":   "Tableau CA",
			"page.desc":    "Resume quebecois pour {user}",
			"hero.greet":   "FRCA_ALLO {user}",
			"og.locale":    "fr_CA",
			"jsonld.label": "FRCA_SCHEMA",
		},
	})

	b.AddCatalog("ar", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "نجم الشمال",
			"page.title":   "لوحة التحكم",
			"page.desc":    "ملخص عربي لـ {user}",
			"hero.greet":   "AR_MARHABA {user}",
			"nav.shared":   "AR_SHARED",
			"og.locale":    "ar_EG",
			"jsonld.label": "AR_SCHEMA",
			"shell.title":  "AR_SHELL_TITLE",
			"icu.invite":   `{role, select, admin {AR_ADMIN {count, plural, zero {لا مهام} one {مهمة واحدة} two {مهمتان} few {# مهام} many {# مهمة} other {# مهمة}}} other {AR_MEMBER {count}}}`,
		},
		Plurals: map[string]i18n.PluralForms{
			"inbox.count": {
				Zero:  "AR لا توجد رسائل ({count})",
				One:   "AR رسالة واحدة ({count})",
				Two:   "AR رسالتان ({count})",
				Few:   "AR {count} رسائل",
				Many:  "AR {count} رسالة",
				Other: "AR {count} رسالة أخرى",
			},
		},
		Selects: map[string]map[string]string{
			"badge.role": {
				"owner": "AR_OWNER",
				"other": "AR_OTHER",
			},
		},
	})

	b.AddCatalog("he", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "כוכב הצפון",
			"page.title":   "לוח בקרה",
			"page.desc":    "תקציר עברי עבור {user}",
			"hero.greet":   "HE_SHALOM {user}",
			"og.locale":    "he_IL",
			"jsonld.label": "HE_SCHEMA",
		},
	})

	b.AddCatalog("de", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "NordStern",
			"page.title":   "Uebersicht",
			"page.desc":    "Deutsche Zusammenfassung fuer {user}",
			"hero.greet":   "DE_HALLO {user}",
			"og.locale":    "de_DE",
			"jsonld.label": "DE_SCHEMA",
		},
	})

	b.AddCatalog("ja", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "北極星",
			"page.title":   "ダッシュボード",
			"page.desc":    "{user}向けの日本語概要",
			"hero.greet":   "JA_KONNICHIWA {user}",
			"og.locale":    "ja_JP",
			"jsonld.label": "JA_SCHEMA",
		},
		Plurals: map[string]i18n.PluralForms{
			"inbox.count": {
				Other: "JA {count}件のメッセージ",
			},
		},
	})

	b.AddCatalog("ru", i18n.Catalog{
		Messages: map[string]string{
			"site.name":    "Полярная",
			"page.title":   "Панель",
			"page.desc":    "Сводка для {user}",
			"hero.greet":   "RU_PRIVET {user}",
			"og.locale":    "ru_RU",
			"jsonld.label": "RU_SCHEMA",
		},
		Plurals: map[string]i18n.PluralForms{
			"inbox.count": {
				One:   "RU {count} сообщение",
				Few:   "RU {count} сообщения",
				Many:  "RU {count} сообщений",
				Other: "RU {count} сообщения",
			},
		},
	})

	b.AddCatalog("pl", i18n.Catalog{
		Plurals: map[string]i18n.PluralForms{
			"inbox.count": {
				One:   "PL {count} wiadomosc",
				Few:   "PL {count} wiadomosci",
				Many:  "PL {count} wiadomosci-many",
				Other: "PL {count} wiadomosci-other",
			},
		},
	})

	return b
}
