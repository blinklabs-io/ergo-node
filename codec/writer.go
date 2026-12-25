// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package codec

// Writer builds the bytes that Reader reads. The zero value is empty and ready
// for use.
type Writer struct {
	data []byte
}

// Result returns everything written so far. Later writes may change it.
func (w *Writer) Result() []byte { return w.data }

// Len returns the number of bytes written so far.
func (w *Writer) Len() int { return len(w.data) }

// Byte writes one byte.
func (w *Writer) Byte(v byte) { w.data = append(w.data, v) }

// Bytes writes v without its length.
func (w *Writer) Bytes(v []byte) { w.data = append(w.data, v...) }

// Uint64 writes v in the fewest bytes.
func (w *Writer) Uint64(v uint64) {
	for v > 0x7f {
		w.data = append(w.data, byte(v)|0x80)
		v >>= 7
	}
	w.data = append(w.data, byte(v))
}

// Uint32 writes v as Uint64 does.
func (w *Writer) Uint32(v uint32) { w.Uint64(uint64(v)) }

// Uint16 writes v as Uint64 does.
func (w *Writer) Uint16(v uint16) { w.Uint64(uint64(v)) }

// Int64 writes v in zigzag form.
func (w *Writer) Int64(v int64) {
	w.Uint64(uint64(v)<<1 ^ uint64(v>>63)) //nolint:gosec // zigzag
}

// Int32 writes v in zigzag form. The reference node extends the sign of the
// 32-bit zigzag value, so a v outside [-2^30, 2^30) takes ten bytes.
func (w *Writer) Int32(v int32) {
	zigzag := v<<1 ^ v>>31
	w.Uint64(uint64(int64(zigzag))) //nolint:gosec // sign extended as in the reference node
}

// Int16 writes v in zigzag form.
func (w *Writer) Int16(v int16) { w.Int32(int32(v)) }

// Option writes the tag that precedes an optional value.
func (w *Writer) Option(present bool) {
	if present {
		w.Byte(1)
	} else {
		w.Byte(0)
	}
}

// Bits writes booleans eight to a byte from the lowest bit up, without their
// number.
func (w *Writer) Bits(bits []bool) {
	packed := make([]byte, (len(bits)+7)/8)
	for i, bit := range bits {
		if bit {
			packed[i/8] |= 1 << (i % 8)
		}
	}
	w.Bytes(packed)
}
