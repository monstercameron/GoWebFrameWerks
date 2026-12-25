//go:build !js || !wasm

package rpc_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func TestIssue277SetCookieAndSetClientCookie(t *testing.T) {
	buf := rpc.NewSSRHeaderBuffer()
	ctx := rpc.WithSSRHeaders(context.Background(), buf, "example.com")

	if err := rpc.SetCookie(ctx, &http.Cookie{Name: "session", Value: "s1", HttpOnly: false}); err != nil {
		t.Fatalf("SetCookie: %v", err)
	}
	if err := rpc.SetClientCookie(ctx, &http.Cookie{Name: "ec_owner", Value: "1"}); err != nil {
		t.Fatalf("SetClientCookie: %v", err)
	}

	rec := httptest.NewRecorder()
	buf.FlushTo(rec.Header())
	cookies := rec.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("got %d cookies, want 2: %+v", len(cookies), cookies)
	}
	if !cookies[0].HttpOnly {
		t.Errorf("SetCookie must force HttpOnly=true, got false")
	}
	if cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/" || !cookies[0].Secure {
		t.Errorf("SetCookie defaults mismatch: %+v", cookies[0])
	}
	if cookies[1].HttpOnly {
		t.Errorf("SetClientCookie must preserve HttpOnly=false, got true")
	}
	if cookies[1].SameSite != http.SameSiteLaxMode || cookies[1].Path != "/" || !cookies[1].Secure {
		t.Errorf("SetClientCookie defaults mismatch: %+v", cookies[1])
	}
}
