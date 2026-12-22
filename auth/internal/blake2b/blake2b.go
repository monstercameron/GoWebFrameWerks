// Package blake2b implements unkeyed BLAKE2b (RFC 7693) with a variable
// output length of 1 to 64 bytes. It exists because the standard library has
// no BLAKE2, and the root module must stay stdlib-only; the argon2 package
// is its only user.
package blake2b

import "encoding/binary"

// Size is the largest digest length in bytes.
const Size = 64

// blockSize is the BLAKE2b message block length in bytes.
const blockSize = 128

var iv = [8]uint64{
	0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
	0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
}

// sigma is the message schedule from RFC 7693 section 2.7. BLAKE2b runs 12
// rounds, so rounds 10 and 11 reuse rows 0 and 1.
var sigma = [10][16]uint8{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
	{11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
	{7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
	{9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
	{2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
	{12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
	{13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
	{6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
	{10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
}

// Digest is an in-progress BLAKE2b computation. The zero value is not usable;
// create one with New. A Digest is not safe for concurrent use.
type Digest struct {
	h    [8]uint64
	t    [2]uint64 // bytes compressed so far, 128-bit counter
	buf  [blockSize]byte
	nbuf int
	size int
}

// New returns a Digest that produces size bytes of output. It panics when size
// is outside 1..64, because the callers in this module pass constants.
func New(size int) *Digest {
	if size < 1 || size > Size {
		panic("blake2b: digest size must be 1..64")
	}
	d := &Digest{size: size}
	d.h = iv
	// Parameter block: digest length, key length 0, fanout 1, depth 1.
	d.h[0] ^= 0x01010000 ^ uint64(size)
	return d
}

// Write adds p to the message. It never returns an error.
func (d *Digest) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		// A full buffer is compressed only once more input arrives, so the
		// final block is always still buffered when Sum runs.
		if d.nbuf == blockSize {
			d.addLen(blockSize)
			d.compress(&d.buf, false)
			d.nbuf = 0
		}
		c := copy(d.buf[d.nbuf:], p)
		d.nbuf += c
		p = p[c:]
	}
	return n, nil
}

// Sum appends the digest of the data written so far to b. It does not change
// the state of d, so more data may be written afterwards.
func (d *Digest) Sum(b []byte) []byte {
	c := *d
	c.addLen(uint64(c.nbuf))
	for i := c.nbuf; i < blockSize; i++ {
		c.buf[i] = 0
	}
	c.compress(&c.buf, true)
	var out [Size]byte
	for i, w := range c.h {
		binary.LittleEndian.PutUint64(out[8*i:], w)
	}
	return append(b, out[:c.size]...)
}

func (d *Digest) addLen(n uint64) {
	d.t[0] += n
	if d.t[0] < n {
		d.t[1]++
	}
}

func (d *Digest) compress(block *[blockSize]byte, last bool) {
	var m [16]uint64
	for i := range m {
		m[i] = binary.LittleEndian.Uint64(block[8*i:])
	}
	var v [16]uint64
	copy(v[:8], d.h[:])
	copy(v[8:], iv[:])
	v[12] ^= d.t[0]
	v[13] ^= d.t[1]
	if last {
		v[14] = ^v[14]
	}
	for r := range 12 {
		s := &sigma[r%10]
		mixG(&v, 0, 4, 8, 12, m[s[0]], m[s[1]])
		mixG(&v, 1, 5, 9, 13, m[s[2]], m[s[3]])
		mixG(&v, 2, 6, 10, 14, m[s[4]], m[s[5]])
		mixG(&v, 3, 7, 11, 15, m[s[6]], m[s[7]])
		mixG(&v, 0, 5, 10, 15, m[s[8]], m[s[9]])
		mixG(&v, 1, 6, 11, 12, m[s[10]], m[s[11]])
		mixG(&v, 2, 7, 8, 13, m[s[12]], m[s[13]])
		mixG(&v, 3, 4, 9, 14, m[s[14]], m[s[15]])
	}
	for i := range d.h {
		d.h[i] ^= v[i] ^ v[i+8]
	}
}

// mixG is the BLAKE2b G mixing function from RFC 7693 section 3.1.
func mixG(v *[16]uint64, a, b, c, d int, x, y uint64) {
	v[a] = v[a] + v[b] + x
	v[d] = rotr(v[d]^v[a], 32)
	v[c] = v[c] + v[d]
	v[b] = rotr(v[b]^v[c], 24)
	v[a] = v[a] + v[b] + y
	v[d] = rotr(v[d]^v[a], 16)
	v[c] = v[c] + v[d]
	v[b] = rotr(v[b]^v[c], 63)
}

func rotr(x uint64, n uint) uint64 {
	return x>>n | x<<(64-n)
}
