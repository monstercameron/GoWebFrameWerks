// Package shared defines portable parallel compute tasks, streaming metrics,
// and zero-reflection wire codecs shared by the native server, Wasm main
// thread, and self-spawning Web Workers.
package shared

import (
	"context"
	"crypto/sha256"
	"hash/fnv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

const hexDigits = "0123456789abcdef"

// PoolReg is the shared parallel task and stream registry bound to both the
// main thread and Web Worker instances.
var PoolReg = parallel.NewRegistry()

// MetricRow represents a live per-worker telemetry row streamed into an rx.KeyedList.
type MetricRow struct {
	WorkerID string
	JobsDone int
	Primes   int
	RingLen  int
	Status   string
}

// HashChunk runs a CPU-intensive iterative FNV-1a + SHA-256 workload over
// zero-copy Transferable parallel.Bytes and returns the lowercase hex digest.
var HashChunk = parallel.Define[parallel.Bytes, string](
	PoolReg,
	"ex10.hash_chunk",
	hashChunkTask,
)

// PrimeBatch counts prime numbers up to limit, designed for multi-core fan-out
// via parallel.Map.
var PrimeBatch = parallel.Define[int, int](
	PoolReg,
	"ex10.prime_batch",
	primeBatchTask,
)

// LiveMetrics streams incremental ListDelta updates directly into a main-thread
// rx.KeyedList via parallel.SyncList using a zero-reflection binary codec.
var LiveMetrics = parallel.DefineStream[int, parallel.ListDelta[string, MetricRow]](
	PoolReg,
	"ex10.live_metrics",
	liveMetricsStream,
	parallel.WithCodec(metricDeltaCodec{}),
)

func hashChunkTask(ctx context.Context, chunk parallel.Bytes) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Mix FNV-1a 64-bit state with 64 rounds of SHA-256 compression.
	h64 := fnv.New64a()
	_, _ = h64.Write(chunk)
	fnvSum := h64.Sum64()

	var seed [8]byte
	appendUint64LE(seed[:0], fnvSum)

	sum := sha256.Sum256(chunk)
	var scratch [40]byte
	for round := 0; round < 64; round++ {
		if round&15 == 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		copy(scratch[:32], sum[:])
		appendUint64LE(scratch[32:32], fnvSum^uint64(round))
		sum = sha256.Sum256(scratch[:])
	}

	var hexOut [64]byte
	for i, b := range sum {
		hexOut[i*2] = hexDigits[b>>4]
		hexOut[i*2+1] = hexDigits[b&0x0f]
	}
	return string(hexOut[:]), nil
}

func primeBatchTask(ctx context.Context, limit int) (int, error) {
	if limit < 2 {
		return 0, ctx.Err()
	}
	count := 1 // 2 is prime
	for n := 3; n <= limit; n += 2 {
		if (n & 511) == 1 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		if isOddPrime(n) {
			count++
		}
	}
	return count, nil
}

func isOddPrime(n int) bool {
	for d := 3; d*d <= n; d += 2 {
		if n%d == 0 {
			return false
		}
	}
	return true
}

func liveMetricsStream(ctx context.Context, rounds int, emit func(parallel.ListDelta[string, MetricRow]) error) error {
	workers := [4]string{"worker-0", "worker-1", "worker-2", "worker-3"}

	initial := make([]MetricRow, len(workers))
	for i, id := range workers {
		initial[i] = MetricRow{
			WorkerID: id,
			JobsDone: 0,
			Primes:   0,
			RingLen:  0,
			Status:   "ready",
		}
	}
	if err := emit(parallel.ListDelta[string, MetricRow]{
		Op:    parallel.DeltaSetAll,
		Items: initial,
	}); err != nil {
		return err
	}

	if rounds > 0 {
		for step := 1; step <= rounds; step++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			idx := (step - 1) % len(workers)
			id := workers[idx]
			primes, err := primeBatchTask(ctx, 500+step*100)
			if err != nil {
				return err
			}
			row := MetricRow{
				WorkerID: id,
				JobsDone: (step-1)/len(workers) + 1,
				Primes:   primes,
				RingLen:  (step * 16) % 256,
				Status:   "active",
			}
			if err := emit(parallel.ListDelta[string, MetricRow]{
				Op:   parallel.DeltaUpsert,
				Key:  id,
				Item: row,
			}); err != nil {
				return err
			}
		}
		return nil
	}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for step := 1; ; step++ {
		idx := (step - 1) % len(workers)
		id := workers[idx]
		primes, err := primeBatchTask(ctx, 500+((step-1)%16)*100)
		if err != nil {
			return err
		}
		row := MetricRow{
			WorkerID: id,
			JobsDone: (step-1)/len(workers) + 1,
			Primes:   primes,
			RingLen:  (step * 16) % 256,
			Status:   "active",
		}
		if err := emit(parallel.ListDelta[string, MetricRow]{
			Op:   parallel.DeltaUpsert,
			Key:  id,
			Item: row,
		}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// metricDeltaCodec serializes parallel.ListDelta[string, MetricRow] without
// reflection or encoding/json so js/wasm Web Workers remain zero-reflect.
type metricDeltaCodec struct{}

func (metricDeltaCodec) Marshal(v any) ([]byte, error) {
	var d parallel.ListDelta[string, MetricRow]
	switch x := v.(type) {
	case parallel.ListDelta[string, MetricRow]:
		d = x
	case *parallel.ListDelta[string, MetricRow]:
		if x == nil {
			return nil, parallel.ErrRejected
		}
		d = *x
	default:
		return nil, parallel.ErrRejected
	}

	buf := make([]byte, 0, 128)
	buf = append(buf, byte(d.Op))
	buf = appendString(buf, d.Key)
	buf = appendUint64LE(buf, uint64(d.ToIndex))
	buf = appendMetricRow(buf, d.Item)
	buf = appendUint32LE(buf, uint32(len(d.Items)))
	for i := range d.Items {
		buf = appendMetricRow(buf, d.Items[i])
	}
	return buf, nil
}

func (metricDeltaCodec) Unmarshal(data []byte, dst any) error {
	out, ok := dst.(*parallel.ListDelta[string, MetricRow])
	if !ok || out == nil || len(data) < 1 {
		return parallel.ErrRejected
	}

	off := 0
	op := parallel.DeltaOp(data[off])
	off++

	key, next, ok := readString(data, off)
	if !ok {
		return parallel.ErrRejected
	}
	off = next

	if off+8 > len(data) {
		return parallel.ErrRejected
	}
	toIdx := int(int64(uint64LE(data[off : off+8])))
	off += 8

	item, next, ok := readMetricRow(data, off)
	if !ok {
		return parallel.ErrRejected
	}
	off = next

	if off+4 > len(data) {
		return parallel.ErrRejected
	}
	count := int(uint32LE(data[off : off+4]))
	off += 4
	if count < 0 || count > 4096 {
		return parallel.ErrRejected
	}

	var items []MetricRow
	if count > 0 {
		items = make([]MetricRow, count)
		for i := 0; i < count; i++ {
			row, nextOff, ok := readMetricRow(data, off)
			if !ok {
				return parallel.ErrRejected
			}
			items[i] = row
			off = nextOff
		}
	}

	*out = parallel.ListDelta[string, MetricRow]{
		Op:      op,
		Key:     key,
		ToIndex: toIdx,
		Item:    item,
		Items:   items,
	}
	return nil
}

func appendUint32LE(dst []byte, v uint32) []byte {
	return append(dst, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func uint32LE(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func appendUint64LE(dst []byte, v uint64) []byte {
	return append(dst,
		byte(v), byte(v>>8), byte(v>>16), byte(v>>24),
		byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56),
	)
}

func uint64LE(b []byte) uint64 {
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
		uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
}

func appendString(dst []byte, s string) []byte {
	dst = appendUint32LE(dst, uint32(len(s)))
	return append(dst, s...)
}

func readString(src []byte, off int) (string, int, bool) {
	if off+4 > len(src) {
		return "", off, false
	}
	n := int(uint32LE(src[off : off+4]))
	off += 4
	if n < 0 || off+n > len(src) {
		return "", off, false
	}
	return string(src[off : off+n]), off + n, true
}

func appendMetricRow(dst []byte, r MetricRow) []byte {
	dst = appendString(dst, r.WorkerID)
	dst = appendUint64LE(dst, uint64(r.JobsDone))
	dst = appendUint64LE(dst, uint64(r.Primes))
	dst = appendUint64LE(dst, uint64(r.RingLen))
	dst = appendString(dst, r.Status)
	return dst
}

func readMetricRow(src []byte, off int) (MetricRow, int, bool) {
	var r MetricRow
	id, next, ok := readString(src, off)
	if !ok {
		return r, off, false
	}
	off = next
	if off+24 > len(src) {
		return r, off, false
	}
	r.WorkerID = id
	r.JobsDone = int(int64(uint64LE(src[off : off+8])))
	r.Primes = int(int64(uint64LE(src[off+8 : off+16])))
	r.RingLen = int(int64(uint64LE(src[off+16 : off+24])))
	off += 24
	status, next, ok := readString(src, off)
	if !ok {
		return r, off, false
	}
	r.Status = status
	return r, next, true
}
