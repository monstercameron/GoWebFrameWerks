//go:build js && wasm

package i18nhead

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestWasmSyncDocumentLangAndHeadCollect(t *testing.T) {
	global := js.Global()
	prevDoc := global.Get("document")
	t.Cleanup(func() {
		if prevDoc.IsUndefined() {
			global.Delete("document")
		} else {
			global.Set("document", prevDoc)
		}
	})

	docEl := global.Get("Object").New()
	docEl.Set("lang", "en")
	docEl.Set("dir", "ltr")
	doc := global.Get("Object").New()
	doc.Set("documentElement", docEl)
	global.Set("document", doc)

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{"title": "EN_TITLE"})
	b.AddMessages("ar", map[string]string{"title": "AR_TITLE"})
	b.AddMessages("sr-Latn", map[string]string{"title": "SR_TITLE"})

	ctx = i18n.WithBundle(ctx, b)
	ctx = i18n.WithLocale(ctx, "en")
	i18n.SyncDocumentLang(ctx)

	cases := []struct {
		locale    string
		wantDir   string
		wantTitle string
	}{
		{"ar", "rtl", "AR_TITLE"},
		{"he", "rtl", "EN_TITLE"},
		{"sr-Latn", "ltr", "SR_TITLE"},
		{"en", "ltr", "EN_TITLE"},
	}

	titleGetter := i18n.BindT(ctx, "title")
	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			i18n.SetLocale(ctx, tc.locale)
			owner.Runtime().Flush()

			if got := docEl.Get("lang").String(); got != tc.locale {
				t.Errorf("documentElement.lang got %q, want %q", got, tc.locale)
			}
			if got := docEl.Get("dir").String(); got != tc.wantDir {
				t.Errorf("documentElement.dir got %q, want %q", got, tc.wantDir)
			}

			hc := head.NewCollector()
			hc.Add(head.BindTitle(titleGetter).(view.HeadDirective))
			hc.Add(head.Alternate(tc.locale, "https://example.com/"+tc.locale).(view.HeadDirective))
			hc.Add(head.JSONLD(`{"name":"</script>"}`).(view.HeadDirective))

			if got := hc.ResolvedTitle(); got != tc.wantTitle {
				t.Errorf("ResolvedTitle() got %q, want %q", got, tc.wantTitle)
			}
			if got := hc.RenderHTML(); got == "" {
				t.Errorf("RenderHTML() returned empty string")
			}
		})
	}
}
