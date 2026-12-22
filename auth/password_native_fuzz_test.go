//go:build !js || !wasm

package auth

import (
	"strings"
	"testing"
)

// FuzzParsePasswordHash checks the PHC parser on arbitrary strings. It must not
// panic, and every string it accepts must be within the limits and must
// re-encode to the identical string, so no second spelling of a hash is
// accepted. Only the parser runs here: hashing at the default cost is too slow
// for fuzzing.
func FuzzParsePasswordHash(f *testing.F) {
	f.Add(cliEncoded)
	f.Add("$argon2id$v=19$m=8,t=1,p=1$c2FsdHNhbHQ$Ng2i2Q")
	f.Add("$argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHQ$")
	f.Add("")
	f.Add("$argon2id$v=19$m=99999999999,t=1,p=1$c2FsdHNhbHQ$Ng2i2Q")
	f.Fuzz(func(t *testing.T, s string) {
		p, err := parsePasswordHash(s)
		if err != nil {
			return
		}
		if p.time < 1 || p.time > maxPasswordTime || p.lanes < 1 || p.lanes > maxPasswordLanes ||
			p.memoryKiB < 8*p.lanes || p.memoryKiB > maxPasswordMemoryKiB {
			t.Fatalf("accepted out-of-range params %+v from %q", p, s)
		}
		if len(p.salt) < minPasswordSaltLen || len(p.salt) > maxPasswordSaltLen ||
			len(p.key) < minPasswordKeyLen || len(p.key) > maxPasswordKeyLen {
			t.Fatalf("accepted bad lengths salt=%d key=%d from %q", len(p.salt), len(p.key), s)
		}
		if re := encodePHC(p.memoryKiB, p.time, p.lanes, p.salt, p.key); re != s {
			t.Fatalf("accepted non-canonical string: %q re-encodes to %q", s, re)
		}
		if strings.Contains(s, " ") {
			t.Fatalf("accepted string with a space: %q", s)
		}
	})
}
