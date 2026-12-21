//go:build fwdev

package app

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestRecordDevtoolsErrorStoresLastError(t *testing.T) {
	t.Cleanup(func() { devtools.RecordLastError(nil) })
	boot := errcode.New(errcode.HydrateBootCorrupt, "bad boot payload", nil)

	tests := []struct {
		name     string
		err      error
		wantCode string
		wantMsg  string
		wantHint string
		wantSet  bool
	}{
		{name: "coded framework error keeps its code and hint", err: boot, wantCode: string(errcode.HydrateBootCorrupt), wantMsg: boot.Error(), wantHint: boot.Hint, wantSet: true},
		{name: "wrapped coded error is found through errors.As", err: errors.Join(errors.New("outer"), boot), wantCode: string(errcode.HydrateBootCorrupt), wantMsg: "outer\n" + boot.Error(), wantHint: boot.Hint, wantSet: true},
		{name: "plain error stores only its message", err: errors.New("boom"), wantMsg: "boom", wantSet: true},
		{name: "nil error leaves nothing recorded", err: nil, wantSet: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			devtools.RecordLastError(nil)
			recordDevtoolsError(tc.err)
			raw := devtools.LastError()
			if !tc.wantSet {
				if raw != nil {
					t.Fatalf("LastError() = %s, want nil", raw)
				}
				return
			}
			var got devErrorEnvelope
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("LastError() = %q, not JSON: %v", raw, err)
			}
			if got.Code != tc.wantCode || got.Message != tc.wantMsg || got.Hint != tc.wantHint {
				t.Errorf("LastError() = %+v, want code=%q message=%q hint=%q", got, tc.wantCode, tc.wantMsg, tc.wantHint)
			}
		})
	}
}
