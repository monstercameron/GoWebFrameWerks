//go:build js && wasm

package storage_test

import (
	"context"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func TestIssue278DeleteCookieWithOptionsWasm(t *testing.T) {
	global := js.Global()
	prevDoc := global.Get("document")
	defer global.Set("document", prevDoc)

	var written string
	doc := js.Global().Get("Object").New()
	define := js.Global().Get("Object").Get("defineProperty")
	setter := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			written = args[0].String()
		}
		return nil
	})
	defer setter.Release()
	getter := js.FuncOf(func(_ js.Value, _ []js.Value) any { return written })
	defer getter.Release()
	define.Invoke(doc, "cookie", map[string]any{"get": getter, "set": setter, "configurable": true})
	global.Set("document", doc)

	err := storage.DeleteCookieWithOptions(context.Background(), "session", storage.CookieOptions{
		Path:     "/admin",
		Domain:   "example.com",
		Secure:   true,
		SameSite: storage.SameSiteLax,
	})
	if err != nil {
		t.Fatalf("DeleteCookieWithOptions: %v", err)
	}
	for _, want := range []string{"session=", "Path=/admin", "Domain=example.com", "Secure", "SameSite=Lax", "Max-Age=0"} {
		if !strings.Contains(written, want) {
			t.Errorf("cookie string %q missing %q", written, want)
		}
	}
}
