// SPDX-License-Identifier: AGPL-3.0-only

package lan

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func TestRevocationEvidenceRequiresDenialAndOrderlyEOF(t *testing.T) {
	frame := func(op byte, payload []byte) []byte {
		t.Helper()
		var b bytes.Buffer
		if err := writeFrame(&b, op, payload); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	denied := frame(errorOp, []byte{2})
	data := frame(dataOp, []byte{1})
	if err := requireReadDenial(iotest.OneByteReader(bytes.NewReader(denied))); err != nil {
		t.Fatalf("complete denial: %v", err)
	}
	for name, wire := range map[string]io.Reader{
		"empty":              bytes.NewReader(nil),
		"incomplete denial":  bytes.NewReader(denied[:len(denied)-1]),
		"unavailable":        bytes.NewReader(frame(errorOp, []byte{3})),
		"authorized empty":   bytes.NewReader(frame(readSizeOp, make([]byte, 8))),
		"data before denial": io.MultiReader(bytes.NewReader(data), bytes.NewReader(denied)),
		"data after denial":  io.MultiReader(bytes.NewReader(denied), bytes.NewReader(data)),
		"reset after denial": io.MultiReader(bytes.NewReader(denied), iotest.ErrReader(errors.New("stream reset"))),
	} {
		t.Run(name, func(t *testing.T) {
			if err := requireReadDenial(wire); err == nil {
				t.Fatal("incomplete or unauthorized evidence accepted as a clean denial")
			}
		})
	}
}
