package idb

var versionedCodecMagic = [4]byte{'F', 'W', 'V', 0x00}

const versionedCodecHeaderSize = 6

// VersionedCodec wraps record encoding and decoding with a 6-byte magic and
// big-endian uint16 version header ("FWV\x00" || uint16(version)).
//
// Encode prefixes payloads emitted by EncodeFn with CurrentVersion.
// Decode inspects the header, dispatches to Decoders[version] when present, and
// falls back to LegacyDecoder for pre-versioning (unversioned) records so apps
// can evolve stored formats without losing existing user data.
type VersionedCodec[T any] struct {
	CurrentVersion uint16
	EncodeFn       func(T) ([]byte, error)
	Decoders       map[uint16]func([]byte) (T, error)
	LegacyDecoder  func([]byte) (T, error)
}

// NewVersionedCodec constructs a VersionedCodec[T].
func NewVersionedCodec[T any](
	currentVersion uint16,
	decoders map[uint16]func([]byte) (T, error),
	encode func(T) ([]byte, error),
	legacyDecoder func([]byte) (T, error),
) VersionedCodec[T] {
	return VersionedCodec[T]{
		CurrentVersion: currentVersion,
		EncodeFn:       encode,
		Decoders:       decoders,
		LegacyDecoder:  legacyDecoder,
	}
}

// InspectRecordVersion checks whether data begins with the 6-byte VersionedCodec
// header ("FWV\x00" + big-endian uint16) and returns its embedded version.
func InspectRecordVersion(data []byte) (version uint16, versioned bool) {
	if len(data) < versionedCodecHeaderSize {
		return 0, false
	}
	if data[0] != versionedCodecMagic[0] ||
		data[1] != versionedCodecMagic[1] ||
		data[2] != versionedCodecMagic[2] ||
		data[3] != versionedCodecMagic[3] {
		return 0, false
	}
	v := uint16(data[4])<<8 | uint16(data[5])
	return v, true
}

// Encode encodes v using EncodeFn and prepends the 6-byte magic+version header.
func (c VersionedCodec[T]) Encode(v T) ([]byte, error) {
	if c.EncodeFn == nil {
		return nil, codecError{msg: "versioned codec encode function is nil"}
	}
	payload, err := c.EncodeFn(v)
	if err != nil {
		return nil, err
	}
	out := make([]byte, versionedCodecHeaderSize+len(payload))
	out[0] = versionedCodecMagic[0]
	out[1] = versionedCodecMagic[1]
	out[2] = versionedCodecMagic[2]
	out[3] = versionedCodecMagic[3]
	out[4] = byte(c.CurrentVersion >> 8)
	out[5] = byte(c.CurrentVersion)
	copy(out[versionedCodecHeaderSize:], payload)
	return out, nil
}

// Decode decodes a versioned record via Decoders[version], or falls back to
// LegacyDecoder if data does not start with the versioned magic header.
func (c VersionedCodec[T]) Decode(data []byte) (T, error) {
	var zero T
	if ver, ok := InspectRecordVersion(data); ok {
		dec, exists := c.Decoders[ver]
		if !exists || dec == nil {
			return zero, codecError{msg: "unsupported record format version"}
		}
		return dec(data[versionedCodecHeaderSize:])
	}
	if c.LegacyDecoder != nil {
		return c.LegacyDecoder(data)
	}
	return zero, codecError{msg: "unversioned record without legacy decoder"}
}
