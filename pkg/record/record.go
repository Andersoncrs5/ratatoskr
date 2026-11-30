package record

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
)

var (
	ErrShortBuffer = errors.New("record: short buffer")
	ErrCorrupt = errors.New("record: corrupt")
)

type Header struct {
	Key   string
	Value []byte
}

type Record struct {
	OffsetDelta    int32
	TimestampDelta int64
	Key            []byte
	Value          []byte
	Headers        []Header
}

func varintSize(v int64) int {
	ux := uint64(v<<1) ^ uint64(v>>63)
	if ux == 0 {
		return 1
	}
	return (bits.Len64(ux) + 6) / 7
}

func nullableSize(b []byte) int {
	if b == nil {
		return varintSize(-1)
	}
	return varintSize(int64(len(b))) + len(b)
}

func appendNullable(dst, b []byte) []byte {
	if b == nil {
		return binary.AppendVarint(dst, -1)
	}
	dst = binary.AppendVarint(dst, int64(len(b)))
	return append(dst, b...)
}

func bodySize(r Record) int {
	n := 1
	n += varintSize(r.TimestampDelta)
	n += varintSize(int64(r.OffsetDelta))
	n += nullableSize(r.Key)
	n += nullableSize(r.Value)
	n += varintSize(int64(len(r.Headers)))
	for _, h := range r.Headers {
		n += varintSize(int64(len(h.Key))) + len(h.Key)
		n += nullableSize(h.Value)
	}
	return n
}

func AppendRecord(dst []byte, r Record) []byte {
	body := bodySize(r)
	dst = slices.Grow(dst, varintSize(int64(body))+body)

	dst = binary.AppendVarint(dst, int64(body))
	dst = append(dst, 0) // attributes
	dst = binary.AppendVarint(dst, r.TimestampDelta)
	dst = binary.AppendVarint(dst, int64(r.OffsetDelta))
	dst = appendNullable(dst, r.Key)
	dst = appendNullable(dst, r.Value)

	dst = binary.AppendVarint(dst, int64(len(r.Headers)))
	for _, h := range r.Headers {
		dst = binary.AppendVarint(dst, int64(len(h.Key)))
		dst = append(dst, h.Key...)
		dst = appendNullable(dst, h.Value)
	}
	return dst
}

const minHeaderSize = 2

func DecodeRecord(src []byte) (Record, int, error) {
	length, n := binary.Varint(src)
	if n == 0 {
		return Record{}, 0, fmt.Errorf("length: %w", ErrShortBuffer)
	}
	if n < 0 {
		return Record{}, 0, fmt.Errorf("length: invalid varint: %w", ErrCorrupt)
	}
	if length < 1 {
		return Record{}, 0, fmt.Errorf("length %d: %w", length, ErrCorrupt)
	}
	if length > int64(len(src)-n) {
		return Record{}, 0, fmt.Errorf("body: need %d bytes, have %d: %w",
			length, len(src)-n, ErrShortBuffer)
	}

	bodyEnd := n + int(length)
	body := src[n:bodyEnd:bodyEnd]
	pos := 0

	readVarint := func(field string) (int64, error) {
		v, read := binary.Varint(body[pos:])
		if read == 0 {
			return 0, fmt.Errorf("%s: incomplete varint: %w", field, ErrCorrupt)
		}
		if read < 0 {
			return 0, fmt.Errorf("%s: invalid varint: %w", field, ErrCorrupt)
		}
		pos += read
		return v, nil
	}

	readNullable := func(field string) ([]byte, error) {
		size, err := readVarint(field)
		if err != nil {
			return nil, err
		}
		if size == -1 {
			return nil, nil
		}
		if size < -1 {
			return nil, fmt.Errorf("%s: invalid length %d: %w", field, size, ErrCorrupt)
		}
		if size > int64(len(body)-pos) {
			return nil, fmt.Errorf("%s: length %d exceeds body: %w", field, size, ErrCorrupt)
		}
		end := pos + int(size)
		b := body[pos:end:end]
		pos = end
		return b, nil
	}

	if attributes := body[pos]; attributes != 0 {
		return Record{}, 0, fmt.Errorf("attributes %#x: %w", attributes, ErrCorrupt)
	}
	pos++

	timestampDelta, err := readVarint("timestamp delta")
	if err != nil {
		return Record{}, 0, err
	}

	offsetDelta, err := readVarint("offset delta")
	if err != nil {
		return Record{}, 0, err
	}
	if offsetDelta < 0 || offsetDelta > math.MaxInt32 {
		return Record{}, 0, fmt.Errorf("offset delta %d out of range: %w", offsetDelta, ErrCorrupt)
	}

	key, err := readNullable("key")
	if err != nil {
		return Record{}, 0, err
	}

	value, err := readNullable("value")
	if err != nil {
		return Record{}, 0, err
	}

	headerCount, err := readVarint("header count")
	if err != nil {
		return Record{}, 0, err
	}
	if headerCount < 0 || headerCount > int64((len(body)-pos)/minHeaderSize) {
		return Record{}, 0, fmt.Errorf("header count %d: %w", headerCount, ErrCorrupt)
	}

	var headers []Header
	if headerCount > 0 {
		headers = make([]Header, 0, int(headerCount))
	}

	for range headerCount {
		keyLength, err := readVarint("header key")
		if err != nil {
			return Record{}, 0, err
		}
		if keyLength < 0 {
			return Record{}, 0, fmt.Errorf("header key: invalid length %d: %w", keyLength, ErrCorrupt)
		}
		if keyLength > int64(len(body)-pos) {
			return Record{}, 0, fmt.Errorf("header key: length %d exceeds body: %w", keyLength, ErrCorrupt)
		}
		end := pos + int(keyLength)
		headerKey := string(body[pos:end])
		pos = end

		headerValue, err := readNullable("header value")
		if err != nil {
			return Record{}, 0, err
		}

		headers = append(headers, Header{Key: headerKey, Value: headerValue})
	}

	if pos != len(body) {
		return Record{}, 0, fmt.Errorf("%d trailing bytes inside body: %w", len(body)-pos, ErrCorrupt)
	}

	return Record{
		OffsetDelta:    int32(offsetDelta),
		TimestampDelta: timestampDelta,
		Key:            key,
		Value:          value,
		Headers:        headers,
	}, bodyEnd, nil
}