package record_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/Andersoncrs5/ratatoskr/pkg/record"
)

func roundTripCases() []struct {
	name string
	rec  record.Record
} {
	return []struct {
		name string
		rec  record.Record
	}{
		{"chave e valor normais", record.Record{OffsetDelta: 3, TimestampDelta: 5, Key: []byte("pedido-42"), Value: []byte("payload")}},
		{"chave nula", record.Record{Key: nil, Value: []byte("v")}},
		{"chave vazia", record.Record{Key: []byte{}, Value: []byte("v")}},
		{"valor nulo (tombstone)", record.Record{Key: []byte("k"), Value: nil}},
		{"valor vazio", record.Record{Key: []byte("k"), Value: []byte{}}},
		{"valor de 1 MiB", record.Record{Key: []byte("k"), Value: bytes.Repeat([]byte{0xAB}, 1<<20)}},
		{"headers com valor nulo e vazio", record.Record{Key: []byte("k"), Value: []byte("v"), Headers: []record.Header{
			{Key: "rt-message-id", Value: []byte("abc")},
			{Key: "nulo", Value: nil},
			{Key: "vazio", Value: []byte{}},
			{Key: "", Value: []byte("chave de header vazia")},
		}}},
		{"timestamp delta negativo", record.Record{TimestampDelta: -1500, Value: []byte("v")}},
		{"extremos", record.Record{OffsetDelta: math.MaxInt32, TimestampDelta: math.MinInt64, Value: []byte("v")}},
	}
}

func TestRecordRoundTrip(t *testing.T) {
	for _, tt := range roundTripCases() {
		t.Run(tt.name, func(t *testing.T) {
			buf := record.AppendRecord(nil, tt.rec)

			got, n, err := record.DecodeRecord(buf)
			if err != nil {
				t.Fatalf("DecodeRecord: erro inesperado: %v", err)
			}
			if n != len(buf) {
				t.Fatalf("n = %d, quero %d", n, len(buf))
			}
			// reflect.DeepEqual distingue nil de []byte{} (bytes.Equal não).
			if !reflect.DeepEqual(got, tt.rec) {
				t.Fatalf("ida e volta divergiu:\n got = %#v\nwant = %#v", got, tt.rec)
			}
		})
	}
}

func TestDecodeRecordPreservesNullVersusEmpty(t *testing.T) {
	in := record.Record{Key: nil, Value: []byte{}, Headers: []record.Header{{Key: "h", Value: nil}}}
	got, _, err := record.DecodeRecord(record.AppendRecord(nil, in))
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != nil {
		t.Errorf("Key: quero nil, veio %#v", got.Key)
	}
	if got.Value == nil {
		t.Errorf("Value: quero []byte{} não nulo, veio nil")
	}
	if got.Headers[0].Value != nil {
		t.Errorf("Header.Value: quero nil, veio %#v", got.Headers[0].Value)
	}
}

func TestDecodeRecordTruncated(t *testing.T) {
	for _, tt := range roundTripCases() {
		if len(tt.rec.Value) > 1024 {
			continue // o caso de 1 MiB deixaria o loop O(n²) lento sem ganho
		}
		t.Run(tt.name, func(t *testing.T) {
			buf := record.AppendRecord(nil, tt.rec)
			for i := range len(buf) {
				_, n, err := record.DecodeRecord(buf[:i])
				if !errors.Is(err, record.ErrShortBuffer) {
					t.Fatalf("buf[:%d]: quero ErrShortBuffer, veio %v", i, err)
				}
				if n != 0 {
					t.Fatalf("buf[:%d]: n = %d com erro, quero 0", i, n)
				}
			}
		})
	}
}

func TestDecodeRecordTrailingGarbage(t *testing.T) {
	in := record.Record{Key: []byte("k"), Value: []byte("v")}
	buf := record.AppendRecord(nil, in)
	size := len(buf)
	buf = append(buf, 0xDE, 0xAD, 0xBE, 0xEF)

	got, n, err := record.DecodeRecord(buf)
	if err != nil {
		t.Fatal(err)
	}
	if n != size {
		t.Fatalf("n = %d, quero %d", n, size)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got = %#v", got)
	}
}

func TestDecodeRecordSequence(t *testing.T) {
	var buf []byte
	for i := range int32(5) {
		buf = record.AppendRecord(buf, record.Record{OffsetDelta: i, Value: []byte{byte(i)}})
	}
	for i := range int32(5) {
		rec, n, err := record.DecodeRecord(buf)
		if err != nil {
			t.Fatalf("registro %d: %v", i, err)
		}
		if rec.OffsetDelta != i {
			t.Fatalf("registro %d: OffsetDelta = %d", i, rec.OffsetDelta)
		}
		buf = buf[n:]
	}
	if len(buf) != 0 {
		t.Fatalf("sobraram %d bytes", len(buf))
	}
}

// body monta um registro à mão: length + corpo.
func body(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return append(binary.AppendVarint(nil, int64(len(b))), b...)
}

// v codifica um varint zigzag.
func v(x int64) []byte { return binary.AppendVarint(nil, x) }

func TestDecodeRecordCorrupt(t *testing.T) {
	tests := []struct {
		name string
		buf  []byte
		want error
	}{
		{"length zero", v(0), record.ErrCorrupt},
		{"length negativo", v(-1), record.ErrCorrupt},
		{"length varint estourado", bytes.Repeat([]byte{0xFF}, 11), record.ErrCorrupt},
		{"attributes != 0", body([]byte{1}, v(0), v(0), v(-1), v(-1), v(0)), record.ErrCorrupt},
		{"keyLength -2", body([]byte{0}, v(0), v(0), v(-2)), record.ErrCorrupt},
		{"key maior que o corpo", body([]byte{0}, v(0), v(0), v(100), []byte("abc")), record.ErrCorrupt},
		{"offsetDelta fora de int32", body([]byte{0}, v(0), v(math.MaxInt32+1), v(-1), v(-1), v(0)), record.ErrCorrupt},
		{"offsetDelta negativo", body([]byte{0}, v(0), v(-1), v(-1), v(-1), v(0)), record.ErrCorrupt},
		{"headerCount negativo", body([]byte{0}, v(0), v(0), v(-1), v(-1), v(-1)), record.ErrCorrupt},
		{"headerCount absurdo", body([]byte{0}, v(0), v(0), v(-1), v(-1), v(math.MaxInt32)), record.ErrCorrupt},
		{"chave de header nula", body([]byte{0}, v(0), v(0), v(-1), v(-1), v(1), v(-1), v(-1)), record.ErrCorrupt},
		{"corpo com bytes sobrando", body([]byte{0}, v(0), v(0), v(-1), v(-1), v(0), []byte{0x00}), record.ErrCorrupt},
		{"campo cortado dentro do corpo", body([]byte{0}, v(0)), record.ErrCorrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, n, err := record.DecodeRecord(tt.buf)
			if !errors.Is(err, tt.want) {
				t.Fatalf("quero %v, veio %v", tt.want, err)
			}
			if n != 0 {
				t.Fatalf("n = %d com erro, quero 0", n)
			}
		})
	}
}

func TestAppendRecordKeepsPrefix(t *testing.T) {
	prefix := []byte("PREFIXO")
	dst := append([]byte(nil), prefix...)
	dst = record.AppendRecord(dst, record.Record{Value: []byte("v")})
	if !bytes.HasPrefix(dst, prefix) {
		t.Fatalf("prefixo destruído: %q", dst)
	}
	if _, _, err := record.DecodeRecord(dst[len(prefix):]); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeRecordAliasingIsCapped(t *testing.T) {
	buf := record.AppendRecord(nil, record.Record{Key: []byte("k"), Value: []byte("valor")})
	orig := append([]byte(nil), buf...)

	rec, _, err := record.DecodeRecord(buf)
	if err != nil {
		t.Fatal(err)
	}
	key := append(rec.Key, 'X', 'X', 'X')
	value := append(rec.Value, 'Y', 'Y', 'Y')

	if string(key) != "kXXX" || string(value) != "valorYYY" {
		t.Fatalf("append inesperado: key=%q value=%q", key, value)
	}
	if !bytes.Equal(buf, orig) {
		t.Fatalf("append em Key/Value sobrescreveu o buffer de origem")
	}
}

func BenchmarkAppendRecord(b *testing.B) {
	rec := record.Record{Key: []byte("pedido-42"), Value: bytes.Repeat([]byte{1}, 200)}
	buf := make([]byte, 0, 512)
	b.ReportAllocs()
	for b.Loop() {
		buf = record.AppendRecord(buf[:0], rec)
	}
}

func BenchmarkDecodeRecord(b *testing.B) {
	buf := record.AppendRecord(nil, record.Record{Key: []byte("pedido-42"), Value: bytes.Repeat([]byte{1}, 200),
		Headers: []record.Header{{Key: "rt-message-id", Value: []byte("0001")}}})
	b.ReportAllocs()
	b.SetBytes(int64(len(buf)))
	for b.Loop() {
		_, _, _ = record.DecodeRecord(buf)
	}
}