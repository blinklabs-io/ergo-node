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

// Package crypto provides the cryptography that consensus depends on, built on
// established libraries.
package crypto

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/decred/dcrd/dcrec/secp256k1/v4"
)

// PointSize is the length of an encoded group element.
const PointSize = secp256k1.PubKeyBytesLenCompressed

// ErrPoint reports bytes that are not a group element.
var ErrPoint = errors.New("invalid group element")

// Point is an element of the secp256k1 group, written multiplicatively as in the
// Ergo documentation. The zero value is the identity. Points are equal when ==
// says so.
type Point struct {
	// Affine and normalized. No point on the curve has a zero y, so zero in both
	// stands for the identity.
	x, y secp256k1.FieldVal
}

// Generator returns the generator of the group.
func Generator() Point {
	var one secp256k1.ModNScalar
	one.SetInt(1)
	var g secp256k1.JacobianPoint
	secp256k1.ScalarBaseMultNonConst(&one, &g)
	return fromJacobian(&g)
}

// GroupOrder returns the number of elements in the group.
func GroupOrder() *big.Int {
	return new(big.Int).Set(secp256k1.Params().N)
}

// ReadPoint reads an encoded group element. As in the reference node, a first
// byte of zero means the identity whatever the other bytes are.
func ReadPoint(r *codec.Reader) (Point, error) {
	data, err := r.Bytes(PointSize)
	if err != nil {
		return Point{}, err
	}
	if data[0] == 0 {
		return Point{}, nil
	}
	key, err := secp256k1.ParsePubKey(data)
	if err != nil {
		return Point{}, fmt.Errorf("%w: %w", ErrPoint, err)
	}
	var p secp256k1.JacobianPoint
	key.AsJacobian(&p)
	return Point{x: p.X, y: p.Y}, nil
}

// Encode returns the compressed encoding, which is all zeros for the identity.
func (p Point) Encode() [PointSize]byte {
	var out [PointSize]byte
	if p.IsIdentity() {
		return out
	}
	out[0] = secp256k1.PubKeyFormatCompressedEven
	if p.y.IsOdd() {
		out[0] = secp256k1.PubKeyFormatCompressedOdd
	}
	p.x.PutBytesUnchecked(out[1:])
	return out
}

// IsIdentity reports whether p is the identity.
func (p Point) IsIdentity() bool { return p.x.IsZero() && p.y.IsZero() }

// Multiply returns the product of p and q.
func (p Point) Multiply(q Point) Point {
	a, b := p.jacobian(), q.jacobian()
	var product secp256k1.JacobianPoint
	secp256k1.AddNonConst(&a, &b, &product)
	return fromJacobian(&product)
}

// Negate returns the inverse of p.
func (p Point) Negate() Point {
	p.y.Negate(1).Normalize()
	return p
}

// Exponentiate returns p to the power of n, which can be negative or larger than
// the group order.
func (p Point) Exponentiate(n *big.Int) Point {
	var reduced [32]byte
	new(big.Int).Mod(n, secp256k1.Params().N).FillBytes(reduced[:])
	var k secp256k1.ModNScalar
	k.SetBytes(&reduced)
	base := p.jacobian()
	var power secp256k1.JacobianPoint
	secp256k1.ScalarMultNonConst(&k, &base, &power)
	return fromJacobian(&power)
}

func (p Point) jacobian() secp256k1.JacobianPoint {
	var one secp256k1.FieldVal
	one.SetInt(1)
	return secp256k1.MakeJacobianPoint(&p.x, &p.y, &one)
}

func fromJacobian(p *secp256k1.JacobianPoint) Point {
	p.Z.Normalize()
	if p.Z.IsZero() {
		return Point{}
	}
	p.ToAffine()
	return Point{x: p.X, y: p.Y}
}
