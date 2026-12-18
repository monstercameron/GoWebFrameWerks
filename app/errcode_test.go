package app

import (
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/fwerr"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestAppCodeOfAndIsCodeAndPanicError(t *testing.T) {
	pe := &PanicError{
		Value:        errors.New("boom"),
		Route:        "/orders/42",
		Component:    "OrderCard",
		RequestID:    "req-123",
		RecentCauses: []string{"signal:orderID"},
	}
	if got := pe.FWCode(); got != string(errcode.ConcPanic) {
		t.Errorf("PanicError.FWCode() = %q, want %q", got, errcode.ConcPanic)
	}
	if got := CodeOf(pe); got != string(errcode.ConcPanic) {
		t.Errorf("app.CodeOf(pe) = %q, want %q", got, errcode.ConcPanic)
	}
	if !IsCode(pe, string(errcode.ConcPanic)) {
		t.Errorf("app.IsCode(pe, FW-CONC-PANIC) = false, want true")
	}

	wrapped := fwerr.New("APP-TEST-WRAPPED", "wrapped panic", pe)
	if got := CodeOf(wrapped); got != "APP-TEST-WRAPPED" {
		t.Errorf("app.CodeOf(wrapped) = %q, want APP-TEST-WRAPPED", got)
	}
	if !IsCode(wrapped, "APP-TEST-WRAPPED") || !IsCode(wrapped, string(errcode.ConcPanic)) {
		t.Errorf("app.IsCode(wrapped) failed to match outer or inner code")
	}

	var nilPE *PanicError
	if nilPE.FWCode() != "" || CodeOf(nilPE) != "" || IsCode(nilPE, string(errcode.ConcPanic)) {
		t.Errorf("nil *PanicError code helpers failed")
	}
}
