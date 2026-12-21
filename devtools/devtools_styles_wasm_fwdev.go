//go:build fwdev && js && wasm

package devtools

import (
	"encoding/json"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// installStylesAPI adds styleSources() to the __FW_DEVTOOLS__ object: the dev
// class map that the dev server joins with Chrome's matched rules for fw_styles
// and fw_css_coverage.
func (s *wasmSession) installStylesAPI(obj js.Value) {
	jsonObj := s.global.Get("JSON")
	obj.Set("styleSources", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		raw, err := json.Marshal(devhook.Styles())
		if err != nil {
			return js.Null()
		}
		return jsonObj.Call("parse", string(raw))
	}))
}
