//go:build !js || !wasm

package tw

import "os"

func defaultWarnDroppedToken(msg string) {
	_, _ = os.Stderr.WriteString(msg + "\n")
}
