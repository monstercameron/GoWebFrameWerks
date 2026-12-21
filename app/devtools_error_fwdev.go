//go:build fwdev

package app

import (
	"encoding/json"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// devErrorEnvelope is the structured error that devtools.LastError returns and
// __FW_DEVTOOLS__.lastError() shows in the browser console.
type devErrorEnvelope struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// recordDevtoolsError stores err as the last framework error for the dev console.
// The client calls it wherever it reports an error, so an error that is shown to
// the user is also visible to lastError() and to the browser-check assertNoErrors step.
func recordDevtoolsError(err error) {
	if b, ok := devErrorJSON(err); ok {
		devtools.RecordLastError(b)
	}
}

// devErrorJSON encodes err as a devErrorEnvelope. It reports false for a nil error
// or when encoding fails, so the caller leaves the previous record in place.
func devErrorJSON(err error) ([]byte, bool) {
	if err == nil {
		return nil, false
	}
	env := devErrorEnvelope{Message: err.Error()}
	var fe *errcode.Error
	if errors.As(err, &fe) {
		env.Code = fe.FWCode()
		env.Hint = fe.Hint
	}
	b, mErr := json.Marshal(env)
	if mErr != nil {
		return nil, false
	}
	return b, true
}
