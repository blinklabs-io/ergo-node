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

package crypto

import (
	"encoding/binary"
	"math/bits"
)

// Field192Size is the length of an encoded element of the binary field.
const Field192Size = 24

// field192Reduction is x^192 modulo the polynomial x^192 + x^7 + x^2 + x + 1.
const field192Reduction = 1<<7 | 1<<2 | 1<<1 | 1

// Field192 is an element of the field with 2^192 elements, whose addition is exclusive
// or. The lowest bit of the first word is the constant coefficient.
type Field192 [3]uint64

// DecodeField192 returns the element with an encoding, which is little-endian.
func DecodeField192(b [Field192Size]byte) Field192 {
	var f Field192
	for i := range f {
		f[i] = binary.LittleEndian.Uint64(b[8*i:])
	}
	return f
}

// Encode returns the little-endian encoding.
func (f Field192) Encode() [Field192Size]byte {
	var b [Field192Size]byte
	for i, word := range f {
		binary.LittleEndian.PutUint64(b[8*i:], word)
	}
	return b
}

// Add returns the sum of f and g.
func (f Field192) Add(g Field192) Field192 {
	return Field192{f[0] ^ g[0], f[1] ^ g[1], f[2] ^ g[2]}
}

// double returns f times x.
func (f Field192) double() Field192 {
	return Field192{
		f[0]<<1 ^ field192Reduction*(f[2]>>63),
		f[1]<<1 | f[0]>>63,
		f[2]<<1 | f[1]>>63,
	}
}

// Multiply returns the product of f and g.
func (f Field192) Multiply(g Field192) Field192 {
	var product Field192
	for i := bitLength(g) - 1; i >= 0; i-- {
		product = product.double()
		if g[i/64]>>(i%64)&1 != 0 {
			product = product.Add(f)
		}
	}
	return product
}

func bitLength(f Field192) int {
	for i := len(f) - 1; i >= 0; i-- {
		if f[i] != 0 {
			return 64*i + bits.Len64(f[i])
		}
	}
	return 0
}

// Invert returns the element whose product with f is one, or zero for zero.
func (f Field192) Invert() Field192 {
	// The power is 2^192 - 2, which has 191 ones followed by a zero.
	power := Field192{1}
	for range 191 {
		power = power.Multiply(power).Multiply(f)
	}
	return power.Multiply(power)
}
