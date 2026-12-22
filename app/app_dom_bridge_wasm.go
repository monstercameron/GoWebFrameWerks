//go:build js && wasm

package app

import (
	"strconv"
	"syscall/js"
	"unicode/utf8"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

const (
	opSetText        int32 = 1
	opSetClass       int32 = 2
	opSetAttr        int32 = 3
	opRemAttr        int32 = 4
	opToggleClassOn  int32 = 5
	opToggleClassOff int32 = 6
	opSetProp        int32 = 7
	opRemoveEl       int32 = 8
	opFreeBatch      int32 = 9
)

type domBridge struct {
	enabled     bool
	mountHTML   js.Value
	getEl       js.Value
	clearParent js.Value
	freeBatch   js.Value
	removeRow   js.Value
	swapRows    js.Value
	flushOps    js.Value

	jsUint8Array js.Value
	jsOpBuf      js.Value
	jsOpCap      int

	opBuf       []byte
	opCount     int
	strBuf      []byte
	strBufSpare []byte
	strU16Len   int
}

func (rt *wasmRuntime) initDOMBridge() {
	if rt.js == nil || jsNil(rt.js.global) {
		return
	}
	b := rt.js.global.Get("__FW_DOM__")
	if jsNil(b) || b.Type() != js.TypeObject {
		return
	}
	// Every member is checked before the first bind call: a partial loader
	// (version skew, third-party loader) must fall back to syscall/js rather
	// than panic on an undefined member.
	fns := [...]js.Value{
		b.Get("mountHTML"), b.Get("flushOps"), b.Get("getEl"), b.Get("clearParent"),
		b.Get("freeBatch"), b.Get("removeRow"), b.Get("swapRows"),
	}
	for _, f := range fns {
		if f.Type() != js.TypeFunction {
			return
		}
	}
	u8 := rt.js.global.Get("Uint8Array")
	if u8.Type() != js.TypeFunction {
		return
	}
	const initCap = 4096
	rt.domBridge = domBridge{
		enabled:      true,
		mountHTML:    fns[0].Call("bind", b),
		getEl:        fns[2].Call("bind", b),
		clearParent:  fns[3].Call("bind", b),
		freeBatch:    fns[4].Call("bind", b),
		removeRow:    fns[5].Call("bind", b),
		swapRows:     fns[6].Call("bind", b),
		flushOps:     fns[1].Call("bind", b),
		jsUint8Array: u8,
		jsOpBuf:      u8.New(initCap),
		jsOpCap:      initCap,
		opBuf:        make([]byte, 0, initCap),
		strBuf:       make([]byte, 0, initCap),
		strBufSpare:  make([]byte, 0, initCap),
	}
}

func (db *domBridge) queueOp(op, batchID, elemIdx int32, s string) {
	off := int32(db.strU16Len)
	var uLen int32
	if s != "" {
		var n int
		s, n = bridgeText(s)
		db.strBuf = append(db.strBuf, s...)
		uLen = int32(n)
		db.strU16Len += n
	}
	db.appendOpRecord(op, batchID, elemIdx, off, uLen)
}

func (db *domBridge) queueOpRaw(op, batchID, elemIdx int32) {
	db.appendOpRecord(op, batchID, elemIdx, 0, 0)
}

func (db *domBridge) queueOpInt(batchID, elemIdx int32, v int) {
	off := int32(db.strU16Len)
	before := len(db.strBuf)
	db.strBuf = strconv.AppendInt(db.strBuf, int64(v), 10)
	n := len(db.strBuf) - before
	db.strU16Len += n
	db.appendOpRecord(opSetText, batchID, elemIdx, off, int32(n))
}

func (db *domBridge) queueOpKV(op, batchID, elemIdx int32, k, v string) {
	off := int32(db.strU16Len)
	k, kLen := bridgeText(k)
	v, vLen := bridgeText(v)
	db.strBuf = append(db.strBuf, k...)
	db.strBuf = append(db.strBuf, 0)
	db.strBuf = append(db.strBuf, v...)
	n := kLen + 1 + vLen
	db.strU16Len += n
	db.appendOpRecord(op, batchID, elemIdx, off, int32(n))
}

func (db *domBridge) appendOpRecord(op, batchID, elemIdx, off, uLen int32) {
	cur := len(db.opBuf)
	need := cur + 20
	if cap(db.opBuf) < need {
		newCap := cap(db.opBuf) * 2
		if newCap < 4096 {
			newCap = 4096
		}
		if newCap < need {
			newCap = need
		}
		nb := make([]byte, need, newCap)
		copy(nb, db.opBuf)
		db.opBuf = nb
	} else {
		db.opBuf = db.opBuf[:need]
	}
	b := db.opBuf[cur:need]
	putI32LE(b[0:4], op)
	putI32LE(b[4:8], batchID)
	putI32LE(b[8:12], elemIdx)
	putI32LE(b[12:16], off)
	putI32LE(b[16:20], uLen)
	db.opCount++
}

func (rt *wasmRuntime) flushDOMOps() {
	db := &rt.domBridge
	if !db.enabled || db.opCount == 0 {
		return
	}
	need := db.opCount * 20
	if db.jsOpCap < need {
		newCap := db.jsOpCap * 2
		if newCap < 4096 {
			newCap = 4096
		}
		if newCap < need {
			newCap = need
		}
		db.jsOpBuf = db.jsUint8Array.New(newCap)
		db.jsOpCap = newCap
	}
	js.CopyBytesToJS(db.jsOpBuf, db.opBuf[:need])
	curStr := db.strBuf
	var strData string
	if len(curStr) > 0 {
		strData = unsafe.String(unsafe.SliceData(curStr), len(curStr))
	}
	opCount := db.opCount

	db.opBuf = db.opBuf[:0]
	db.opCount = 0
	db.strBuf = db.strBufSpare[:0]
	db.strBufSpare = nil
	db.strU16Len = 0

	db.flushOps.Invoke(db.jsOpBuf, opCount, strData)
	if devhook.Enabled {
		checkDuplicateIDs(js.Global().Get("document"))
	}
	if cap(curStr) <= 1<<20 {
		db.strBufSpare = curStr[:0]
	}
}

func putI32LE(b []byte, v int32) {
	u := uint32(v)
	b[0] = byte(u)
	b[1] = byte(u >> 8)
	b[2] = byte(u >> 16)
	b[3] = byte(u >> 24)
}

// bridgeText returns s as the bridge will carry it and its UTF-16 length. The
// JS side reads the string buffer through the same decoder that converts a Go
// string to a JS value, so a string that is not valid UTF-8 (for example one
// sliced mid-character) has a different length there than its bytes suggest.
// Such a string is converted by that decoder here, so the offsets and the
// carried text match what JS sees. Valid strings, the common case, only take
// the scan and allocate nothing.
func bridgeText(s string) (string, int) {
	n, ok := utf16Units(s)
	if ok {
		return s, n
	}
	// The decoded text is valid UTF-8 with no lone surrogates, so its UTF-16
	// length is the count of the valid form.
	s = js.ValueOf(s).String()
	n, _ = utf16Units(s)
	return s, n
}

func utf16Len(s string) int {
	n, _ := utf16Units(s)
	return n
}

// utf16Units returns the UTF-16 length of s and whether s is valid UTF-8.
func utf16Units(s string) (int, bool) {
	n := len(s)
	i := 0
	for i+8 <= n {
		if (s[i] | s[i+1] | s[i+2] | s[i+3] | s[i+4] | s[i+5] | s[i+6] | s[i+7]) >= 0x80 {
			return utf16UnitsSlow(s, i)
		}
		i += 8
	}
	for ; i < n; i++ {
		if s[i] >= 0x80 {
			return utf16UnitsSlow(s, i)
		}
	}
	return n, true
}

func utf16UnitsSlow(s string, start int) (int, bool) {
	n := start
	valid := true
	for i := start; i < len(s); {
		b := s[i]
		if b < 0x80 {
			n++
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			valid = false
		}
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
		i += sz
	}
	return n, valid
}
