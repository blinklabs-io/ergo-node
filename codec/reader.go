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

// Package codec reads and writes the primitives that all Ergo formats are built
// from. It accepts, rejects and truncates exactly what the reference node does,
// so some behavior looks wrong and is not: consensus depends on it.
//
// Integers are little-endian base 128 with a continuation bit (VLQ). Signed ones
// are zigzag encoded first. Encodings longer than necessary are valid, so a
// value that is read and written again can have different bytes.
package codec

import (
	"errors"
	"fmt"
	"math"
)

var (
	// ErrUnexpectedEnd reports a read past the end of the input.
	ErrUnexpectedEnd = errors.New("unexpected end of input")
	// ErrRange reports an integer or length outside the range of its type.
	ErrRange = errors.New("value out of range")
	// ErrLimit reports a read that starts beyond the reader's limit. This is
	// validation rule 1014 of the reference node, which treats it differently
	// from other errors in scripts.
	ErrLimit = errors.New("position limit exceeded")
)

// Reader reads primitives from a byte slice. After an error its position is
// unspecified.
type Reader struct {
	data  []byte
	pos   int
	limit int
}

// NewReader returns a reader of data, which must not change while the reader or
// anything returned by Bytes is in use.
func NewReader(data []byte) *Reader {
	return &Reader{data: data, limit: len(data)}
}

// Position returns the number of bytes before the next read.
func (r *Reader) Position() int { return r.pos }

// Remaining returns the number of bytes up to the end of the input, whatever
// the limit.
func (r *Reader) Remaining() int { return len(r.data) - r.pos }

// Seek moves to a position in the input.
func (r *Reader) Seek(position int) error {
	if position < 0 || position > len(r.data) {
		return ErrUnexpectedEnd
	}
	r.pos = position
	return nil
}

// Limit returns the highest position at which a read may start.
func (r *Reader) Limit() int { return r.limit }

// SetLimit changes the limit. A read that starts at or before the limit may
// continue past it. Callers that set a limit for one object restore the previous
// one afterwards.
func (r *Reader) SetLimit(position int) { r.limit = position }

func (r *Reader) checkLimit() error {
	if r.pos > r.limit {
		return fmt.Errorf("%w: limit %d, position %d", ErrLimit, r.limit, r.pos)
	}
	return nil
}

// Peek returns the next byte without advancing. It ignores the limit.
func (r *Reader) Peek() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, ErrUnexpectedEnd
	}
	return r.data[r.pos], nil
}

// Byte reads one byte.
func (r *Reader) Byte() (byte, error) {
	if err := r.checkLimit(); err != nil {
		return 0, err
	}
	b, err := r.Peek()
	if err == nil {
		r.pos++
	}
	return b, err
}

// Uint64 reads an unsigned integer of up to ten bytes. Only the lowest bit of a
// tenth byte counts.
func (r *Reader) Uint64() (uint64, error) {
	if err := r.checkLimit(); err != nil {
		return 0, err
	}
	var v uint64
	for shift := 0; shift < 64; shift += 7 {
		if r.pos >= len(r.data) {
			return 0, ErrUnexpectedEnd
		}
		b := r.data[r.pos]
		r.pos++
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v, nil
		}
	}
	return 0, fmt.Errorf("%w: integer longer than ten bytes", ErrRange)
}

// Uint32 reads an unsigned integer and rejects one above 32 bits.
func (r *Reader) Uint32() (uint32, error) {
	v, err := r.Uint64()
	if err != nil {
		return 0, err
	}
	if v > math.MaxUint32 {
		return 0, fmt.Errorf("%w: %d as 32 bits", ErrRange, v)
	}
	return uint32(v), nil
}

// Uint31 reads an unsigned integer and rejects one above 31 bits. The reference
// node uses it for lengths and heights.
func (r *Reader) Uint31() (int32, error) {
	v, err := r.Uint64()
	if err != nil {
		return 0, err
	}
	if v > math.MaxInt32 {
		return 0, fmt.Errorf("%w: %d as 31 bits", ErrRange, v)
	}
	return int32(v), nil
}

// Uint16 reads an unsigned integer, drops all but its low 32 bits, and rejects
// the result if it is above 16 bits.
func (r *Reader) Uint16() (uint16, error) {
	v, err := r.Uint64()
	if err != nil {
		return 0, err
	}
	low := uint32(v) //nolint:gosec // truncated as in the reference node
	if low > math.MaxUint16 {
		return 0, fmt.Errorf("%w: %d as 16 bits", ErrRange, low)
	}
	return uint16(low), nil
}

// Int64 reads a signed integer.
func (r *Reader) Int64() (int64, error) {
	v, err := r.Uint64()
	return int64(v>>1) ^ -int64(v&1), err //nolint:gosec // zigzag
}

// Int32 reads a signed integer and drops all but the low 32 bits of its zigzag
// form.
func (r *Reader) Int32() (int32, error) {
	v, err := r.Uint64()
	low := uint32(v)                          //nolint:gosec // truncated as in the reference node
	return int32(low>>1) ^ -int32(low&1), err //nolint:gosec // zigzag
}

// Int16 reads a signed integer as Int32 does and drops all but its low 16 bits.
func (r *Reader) Int16() (int16, error) {
	v, err := r.Int32()
	return int16(v), err //nolint:gosec // truncated as in the reference node
}

// Option reads the tag that precedes an optional value and reports whether the
// value follows. Any tag but zero means that it does.
func (r *Reader) Option() (bool, error) {
	b, err := r.Byte()
	return b != 0, err
}

// Bytes reads n bytes. The result shares memory with the input.
func (r *Reader) Bytes(n int) ([]byte, error) {
	if err := r.checkLimit(); err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, fmt.Errorf("%w: length %d", ErrRange, n)
	}
	if n > r.Remaining() {
		return nil, ErrUnexpectedEnd
	}
	end := r.pos + n
	b := r.data[r.pos:end:end]
	r.pos = end
	return b, nil
}

// BytesUpTo reads n bytes, or all that remain if there are fewer. The result
// shares memory with the input.
func (r *Reader) BytesUpTo(n int) ([]byte, error) {
	return r.Bytes(min(n, r.Remaining()))
}

// Bits reads n booleans, eight to a byte from the lowest bit up. It ignores the
// unused bits of the last byte.
func (r *Reader) Bits(n int) ([]bool, error) {
	if err := r.checkLimit(); err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, fmt.Errorf("%w: length %d", ErrRange, n)
	}
	size := n / 8
	if n%8 != 0 {
		size++
	}
	packed, err := r.Bytes(size)
	if err != nil {
		return nil, err
	}
	bits := make([]bool, n)
	for i := range bits {
		bits[i] = packed[i/8]>>(i%8)&1 == 1
	}
	return bits, nil
}
