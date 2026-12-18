package shared

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

// XSSPayload is a </script> breakout payload used to verify __fw_boot JSON escaping.
const XSSPayload = "</script><img src=x onerror=alert(1)>"

// EchoReq is the request payload for the Echo RPC query.
type EchoReq struct {
	Message string `json:"message"`
}

// EchoRes is the response payload for the Echo RPC query.
type EchoRes struct {
	Reply string `json:"reply"`
}

// NoteReq is the request payload for the SaveNote RPC action.
type NoteReq struct {
	Text string `json:"text"`
}

// NoteRes is the response payload for the SaveNote RPC action.
type NoteRes struct {
	Saved string `json:"saved"`
	Bytes int    `json:"bytes"`
}

// HashRes is returned by HashBytesTask running inside a Web Worker.
type HashRes struct {
	Len int    `json:"len"`
	Sum uint64 `json:"sum"`
}

// RPC is the shared RPC contract registry.
var RPC = rpc.NewRegistry()

// Echo is a typed RPC query.
var Echo = rpc.Query[EchoReq, EchoRes](RPC, "e2e.echo")

// SaveNote is a typed RPC action.
var SaveNote = rpc.Action[NoteReq, NoteRes](RPC, "e2e.saveNote")

// ParallelReg is the shared parallel task registry.
var ParallelReg = parallel.NewRegistry()

// HashBytesTask computes a deterministic FNV-1a 64-bit checksum over transferred
// parallel.Bytes inside a same-binary Web Worker.
var HashBytesTask = parallel.Define[parallel.Bytes, string](
	ParallelReg,
	"e2e.hashBytes",
	func(ctx context.Context, data parallel.Bytes) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		h := fnv.New64a()
		// Mix multiple passes so the worker does measurable CPU work.
		var buf [8]byte
		for pass := 0; pass < 4; pass++ {
			binary.LittleEndian.PutUint64(buf[:], uint64(pass))
			_, _ = h.Write(buf[:])
			_, _ = h.Write(data)
		}
		return "len=" + strconv.Itoa(len(data)) + " sum=" + strconv.FormatUint(h.Sum64(), 10), nil
	},
)

// NewI18nBundle returns the E2E translation bundle supporting English (LTR) and Arabic (RTL).
func NewI18nBundle() *i18n.Bundle {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{
		"title":       "GoWebFrameWerks E2E",
		"greeting":    "Hello, {name}!",
		"switch_lang": "Switch to Arabic (RTL)",
	})
	b.AddMessages("ar", map[string]string{
		"title":       "اختبار GoWebFrameWerks",
		"greeting":    "مرحبا، {name}!",
		"switch_lang": "Switch to English (LTR)",
	})
	return b
}
