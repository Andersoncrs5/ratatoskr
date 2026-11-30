//go:build !race

package record_test

import (
	"bytes"
	"testing"

	"github.com/Andersoncrs5/ratatoskr/pkg/record"
)

func TestAppendRecordSingleAllocation(t *testing.T) {
	rec := record.Record{Key: []byte("pedido-42"), Value: bytes.Repeat([]byte{1}, 200),
		Headers: []record.Header{{Key: "a", Value: []byte("b")}, {Key: "c", Value: nil}}}
	allocs := testing.AllocsPerRun(100, func() {
		_ = record.AppendRecord(nil, rec)
	})
	if allocs > 1 {
		t.Fatalf("AppendRecord com dst nil fez %.0f alocações, quero 1", allocs)
	}
}

func TestDecodeRecordNoAllocWithoutHeaders(t *testing.T) {
	buf := record.AppendRecord(nil, record.Record{Key: []byte("k"), Value: []byte("v")})
	allocs := testing.AllocsPerRun(100, func() {
		_, _, _ = record.DecodeRecord(buf)
	})
	if allocs != 0 {
		t.Fatalf("DecodeRecord sem headers fez %.0f alocações, quero 0", allocs)
	}
}