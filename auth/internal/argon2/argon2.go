// Package argon2 implements the Argon2id password-hashing function from
// RFC 9106 (version 0x13). It is the stdlib-only core of auth.HashPassword;
// the root module cannot depend on golang.org/x/crypto/argon2.
//
// Only the derivation is here. Encoding, parameter limits and comparison
// belong to the caller.
package argon2

import (
	"encoding/binary"
	"errors"
	"math"

	"github.com/monstercameron/GoWebFrameWerks/auth/internal/blake2b"
)

const (
	// Version is the Argon2 version number 0x13 (RFC 9106 section 3.1).
	Version = 0x13

	typeID        = 2 // Argon2id
	blockBytes    = 1024
	blockWords    = blockBytes / 8
	addrPerBlock  = blockWords // pseudo-random values per address block
	syncPoints    = 4          // slices per pass
	minKeyLen     = 4          // RFC 9106 section 3.2 (H' output length)
	minSaltLen    = 8
	maxInputBytes = math.MaxUint32
)

// block is a 1024-byte Argon2 block as 128 little-endian 64-bit words.
type block [blockWords]uint64

// ErrParams reports time, memory, lane or length parameters that RFC 9106
// does not allow.
var ErrParams = errors.New("auth: argon2 parameters out of range")

// IDKey derives keyLen bytes with Argon2id.
//
// timeCost is the number of passes, memoryKiB the memory in KiB (rounded
// down to a multiple of 4*lanes as RFC 9106 requires), and lanes the
// parallelism degree. The lanes are computed one after another, so the
// result does not depend on threading. Memory is allocated as memoryKiB
// before anything else, so the caller must bound it.
func IDKey(password, salt, secret, ad []byte, timeCost, memoryKiB, lanes, keyLen uint32) ([]byte, error) {
	if timeCost < 1 || lanes < 1 || lanes > 0xFFFFFF || keyLen < minKeyLen || len(salt) < minSaltLen {
		return nil, ErrParams
	}
	if memoryKiB < 8*lanes {
		return nil, ErrParams
	}
	for _, n := range []int{len(password), len(salt), len(secret), len(ad)} {
		if uint64(n) > maxInputBytes {
			return nil, ErrParams
		}
	}

	// m' is the memory actually used: the largest multiple of 4*lanes not
	// above memoryKiB (RFC 9106 section 3.2 step 3).
	mBlocks := 4 * lanes * (memoryKiB / (4 * lanes))
	q := mBlocks / lanes // columns per lane
	segLen := q / syncPoints

	h0 := initialHash(password, salt, secret, ad, timeCost, memoryKiB, lanes, keyLen)
	mem := make([]block, mBlocks)

	for l := range lanes {
		var in [72]byte
		copy(in[:64], h0[:])
		binary.LittleEndian.PutUint32(in[68:], l)
		binary.LittleEndian.PutUint32(in[64:], 0)
		fromBytes(&mem[l*q], hPrime(in[:], blockBytes))
		binary.LittleEndian.PutUint32(in[64:], 1)
		fromBytes(&mem[l*q+1], hPrime(in[:], blockBytes))
	}

	m := &machine{mem: mem, lanes: lanes, q: q, segLen: segLen, mBlocks: mBlocks, timeCost: timeCost}
	for pass := range timeCost {
		for slice := range uint32(syncPoints) {
			for lane := range lanes {
				m.fillSegment(pass, slice, lane)
			}
		}
	}

	var final block
	for l := range lanes {
		last := &mem[l*q+q-1]
		for i := range final {
			final[i] ^= last[i]
		}
	}
	return hPrime(toBytes(&final), keyLen), nil
}

// machine holds the state of one Argon2id derivation.
type machine struct {
	mem      []block
	lanes    uint32
	q        uint32 // lane length in blocks
	segLen   uint32
	mBlocks  uint32
	timeCost uint32
}

// initialHash computes H0 (RFC 9106 section 3.2 step 1).
func initialHash(password, salt, secret, ad []byte, timeCost, memoryKiB, lanes, keyLen uint32) [blockSizeH0]byte {
	h := blake2b.New(blockSizeH0)
	var buf [4]byte
	for _, v := range []uint32{lanes, keyLen, memoryKiB, timeCost, Version, typeID} {
		binary.LittleEndian.PutUint32(buf[:], v)
		h.Write(buf[:])
	}
	for _, field := range [][]byte{password, salt, secret, ad} {
		binary.LittleEndian.PutUint32(buf[:], uint32(len(field)))
		h.Write(buf[:])
		h.Write(field)
	}
	var out [blockSizeH0]byte
	h.Sum(out[:0])
	return out
}

const blockSizeH0 = 64

// hPrime is the variable-length BLAKE2b hash H' (RFC 9106 section 3.3). For
// lengths up to 64 bytes it is plain BLAKE2b over LE32(tau) || x; for longer
// outputs it chains 64-byte BLAKE2b digests and keeps 32 bytes of each.
func hPrime(x []byte, tau uint32) []byte {
	prefix := binary.LittleEndian.AppendUint32(nil, tau)
	if tau <= blake2b.Size {
		h := blake2b.New(int(tau))
		h.Write(prefix)
		h.Write(x)
		return h.Sum(nil)
	}
	out := make([]byte, 0, tau)
	h := blake2b.New(blake2b.Size)
	h.Write(prefix)
	h.Write(x)
	v := h.Sum(nil)
	r := (tau+31)/32 - 2
	out = append(out, v[:32]...)
	for range r - 1 {
		v = digest64(v)
		out = append(out, v[:32]...)
	}
	last := blake2b.New(int(tau - 32*r))
	last.Write(v)
	return last.Sum(out)
}

func digest64(x []byte) []byte {
	h := blake2b.New(blake2b.Size)
	h.Write(x)
	return h.Sum(nil)
}

// fillSegment computes one slice of one lane in one pass (RFC 9106 section
// 3.4). Argon2id uses data-independent addresses only in the first half of
// the first pass, so the reference index does not leak password bits there.
func (m *machine) fillSegment(pass, slice, lane uint32) {
	dataIndependent := pass == 0 && slice < 2
	var input, zero, addr, tmp block
	if dataIndependent {
		input[0] = uint64(pass)
		input[1] = uint64(lane)
		input[2] = uint64(slice)
		input[3] = uint64(m.mBlocks)
		input[4] = uint64(m.timeCost)
		input[5] = typeID
	}
	start := uint32(0)
	if pass == 0 && slice == 0 {
		start = 2 // blocks 0 and 1 of every lane are already filled
		if dataIndependent {
			nextAddresses(&addr, &input, &zero, &tmp)
		}
	}

	for i := start; i < m.segLen; i++ {
		col := slice*m.segLen + i
		prev := lane*m.q + (col+m.q-1)%m.q
		var pr uint64
		if dataIndependent {
			if i%addrPerBlock == 0 {
				nextAddresses(&addr, &input, &zero, &tmp)
			}
			pr = addr[i%addrPerBlock]
		} else {
			pr = m.mem[prev][0]
		}
		j1 := uint32(pr)
		j2 := uint32(pr >> 32)

		refLane := lane
		if !(pass == 0 && slice == 0) {
			refLane = j2 % m.lanes
		}
		refCol := m.indexAlpha(pass, slice, i, j1, refLane == lane)
		ref := refLane*m.q + refCol
		cur := lane*m.q + col
		fillBlock(&m.mem[prev], &m.mem[ref], &m.mem[cur], pass != 0)
	}
}

// indexAlpha maps the pseudo-random value j1 to a reference column in the
// reference lane (RFC 9106 section 3.4.1.2). i is the index inside the slice.
func (m *machine) indexAlpha(pass, slice, i, j1 uint32, sameLane bool) uint32 {
	var area int64 // size of the reference area
	var start uint64
	q, seg := int64(m.q), int64(m.segLen)
	if pass == 0 {
		switch {
		case slice == 0:
			area = int64(i) - 1
		case sameLane:
			area = int64(slice)*seg + int64(i) - 1
		case i == 0:
			area = int64(slice)*seg - 1
		default:
			area = int64(slice) * seg
		}
	} else {
		start = uint64(slice+1) * uint64(seg)
		switch {
		case sameLane:
			area = q - seg + int64(i) - 1
		case i == 0:
			area = q - seg - 1
		default:
			area = q - seg
		}
	}
	x := uint64(j1)
	x = (x * x) >> 32
	y := (uint64(area) * x) >> 32
	z := uint64(area) - 1 - y
	return uint32((start + z) % uint64(m.q))
}

// nextAddresses produces the next 128 pseudo-random values for the
// data-independent addressing mode (RFC 9106 section 3.4.2).
func nextAddresses(addr, input, zero, tmp *block) {
	input[6]++
	fillBlock(zero, input, tmp, false)
	fillBlock(zero, tmp, addr, false)
}

// fillBlock sets dst = G(prev, ref), or dst ^= G(prev, ref) when withXor is
// set (passes after the first, RFC 9106 section 3.4 version 0x13).
func fillBlock(prev, ref, dst *block, withXor bool) {
	var r, z block
	for i := range r {
		r[i] = prev[i] ^ ref[i]
	}
	z = r
	// Row rounds over 16 consecutive words, then column rounds over 16 words
	// taken two at a time from each row (RFC 9106 section 3.6).
	for i := range 8 {
		permute((*[16]uint64)(z[16*i : 16*i+16]))
	}
	for j := range 8 {
		var v [16]uint64
		for k := range 8 {
			v[2*k] = z[16*k+2*j]
			v[2*k+1] = z[16*k+2*j+1]
		}
		permute(&v)
		for k := range 8 {
			z[16*k+2*j] = v[2*k]
			z[16*k+2*j+1] = v[2*k+1]
		}
	}
	for i := range r {
		out := z[i] ^ r[i]
		if withXor {
			out ^= dst[i]
		}
		dst[i] = out
	}
}

// permute is the BLAKE2b round with the message words replaced by the
// multiplication-based GB mixer of RFC 9106 section 3.6.
func permute(v *[16]uint64) {
	gb(v, 0, 4, 8, 12)
	gb(v, 1, 5, 9, 13)
	gb(v, 2, 6, 10, 14)
	gb(v, 3, 7, 11, 15)
	gb(v, 0, 5, 10, 15)
	gb(v, 1, 6, 11, 12)
	gb(v, 2, 7, 8, 13)
	gb(v, 3, 4, 9, 14)
}

func gb(v *[16]uint64, a, b, c, d int) {
	v[a] = v[a] + v[b] + 2*lo32(v[a])*lo32(v[b])
	v[d] = rotr(v[d]^v[a], 32)
	v[c] = v[c] + v[d] + 2*lo32(v[c])*lo32(v[d])
	v[b] = rotr(v[b]^v[c], 24)
	v[a] = v[a] + v[b] + 2*lo32(v[a])*lo32(v[b])
	v[d] = rotr(v[d]^v[a], 16)
	v[c] = v[c] + v[d] + 2*lo32(v[c])*lo32(v[d])
	v[b] = rotr(v[b]^v[c], 63)
}

func lo32(x uint64) uint64 { return x & 0xffffffff }

func rotr(x uint64, n uint) uint64 { return x>>n | x<<(64-n) }

func fromBytes(b *block, src []byte) {
	for i := range b {
		b[i] = binary.LittleEndian.Uint64(src[8*i:])
	}
}

func toBytes(b *block) []byte {
	out := make([]byte, blockBytes)
	for i, w := range b {
		binary.LittleEndian.PutUint64(out[8*i:], w)
	}
	return out
}
