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

package sigma

import (
	"cmp"
	"math"
	"math/big"
	"math/bits"
)

// toNumber converts a number that is known to fit to a type of at most 64 bits.
func toNumber(t Primitive, v int64) any {
	switch t { //nolint:exhaustive // the other types are not small numbers
	case Byte:
		return int8(v) //nolint:gosec // wraps as in the reference node
	case Short:
		return int16(v) //nolint:gosec // wraps as in the reference node
	case Int:
		return int32(v) //nolint:gosec // wraps as in the reference node
	default:
		return v
	}
}

// numberBits returns the size of a number type of at most 64 bits.
func numberBits(t Primitive) int { return 8 << (t - Byte) }

// toNumberExact converts a number and fails if it does not fit.
func toNumberExact(t Primitive, v int64) (any, error) {
	if limit := int64(1) << (numberBits(t) - 1); t != Long && (v < -limit || v >= limit) {
		return nil, malformed("%s overflow", t)
	}
	return toNumber(t, v), nil
}

// signed checks that a result fits in a BigInt.
func signed(v *big.Int) (any, error) {
	if !fitsBigInt(v) {
		return nil, malformed("big integer of %d bits", v.BitLen())
	}
	return v, nil
}

// unsigned checks that a result fits in an UnsignedBigInt.
func unsigned(v *big.Int) (any, error) {
	if !fitsUnsigned(v) {
		return nil, malformed("unsigned integer out of range")
	}
	return Unsigned{v}, nil
}

func (e *evaluator) arithmetic(op *Operation, env *environment) (any, error) {
	a, err := e.eval(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	b, err := e.eval(op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	t, ok := op.typ.(Primitive)
	if !ok || !isNumeric(t) {
		return nil, malformed("arithmetic on %v", op.typ)
	}
	cost := arithmeticCosts[op.Code]
	if t == BigInt {
		err = e.add(cost.big)
	} else {
		err = e.add(cost.small)
	}
	if err != nil {
		return nil, err
	}
	if !isPrimitive(a, t) || !isPrimitive(b, t) {
		return nil, malformed("arithmetic on %T and %T as %s", a, b, t)
	}
	switch a := a.(type) {
	case *big.Int:
		v, err := bigArithmetic(op.Code, a, b.(*big.Int))
		if err != nil {
			return nil, err
		}
		if op.Code != Plus && op.Code != Minus && op.Code != Multiply && !e.version.v3Tree() {
			// The lowest number divided by minus one is too large by one, and older
			// scripts can go on with it.
			return v, nil
		}
		return signed(v)
	case Unsigned:
		v, err := bigArithmetic(op.Code, a.Int, b.(Unsigned).Int)
		if err != nil {
			return nil, err
		}
		return unsigned(v)
	default:
		x, _ := smallNumber(a)
		y, _ := smallNumber(b)
		return smallArithmetic(op.Code, t, x, y)
	}
}

func bigArithmetic(code Opcode, a, b *big.Int) (*big.Int, error) {
	r := new(big.Int)
	switch code { //nolint:exhaustive // the caller passes arithmetic only
	case Plus:
		return r.Add(a, b), nil
	case Minus:
		return r.Sub(a, b), nil
	case Multiply:
		return r.Mul(a, b), nil
	case Division:
		if b.Sign() == 0 {
			return nil, malformed("division by zero")
		}
		return r.Quo(a, b), nil
	case Modulo:
		if b.Sign() <= 0 {
			return nil, malformed("modulus is not positive")
		}
		return r.Mod(a, b), nil
	case Min:
		if a.Cmp(b) > 0 {
			a = b
		}
		return a, nil
	default:
		if a.Cmp(b) < 0 {
			a = b
		}
		return a, nil
	}
}

func smallArithmetic(code Opcode, t Primitive, a, b int64) (any, error) {
	switch code { //nolint:exhaustive // the caller passes arithmetic only
	case Plus:
		r := a + b
		if (a >= 0) == (b >= 0) && (r >= 0) != (a >= 0) {
			return nil, malformed("%s overflow", t)
		}
		return toNumberExact(t, r)
	case Minus:
		r := a - b
		if (a >= 0) != (b >= 0) && (r >= 0) != (a >= 0) {
			return nil, malformed("%s overflow", t)
		}
		return toNumberExact(t, r)
	case Multiply:
		high, low := bits.Mul64(magnitude(a), magnitude(b))
		negative := (a < 0) != (b < 0)
		if high != 0 || low > math.MaxInt64 && (!negative || low != 1<<63) {
			return nil, malformed("%s overflow", t)
		}
		return toNumberExact(t, a*b)
	case Division, Modulo:
		if b == 0 {
			return nil, malformed("division by zero")
		}
		if code == Modulo {
			return toNumber(t, a%b), nil
		}
		return toNumber(t, a/b), nil
	case Min:
		return toNumber(t, min(a, b)), nil
	default:
		return toNumber(t, max(a, b)), nil
	}
}

func magnitude(v int64) uint64 {
	if v < 0 {
		return -uint64(v) //nolint:gosec // also right for the smallest number
	}
	return uint64(v)
}

func (e *evaluator) negation(op *Operation, env *environment) (any, error) {
	v, err := e.eval(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	t, ok := op.typ.(Primitive)
	if !ok || !isPrimitive(v, t) {
		return nil, malformed("negation of %T as %v", v, op.typ)
	}
	if err := e.add(operationCosts[Negation]); err != nil {
		return nil, err
	}
	if v, ok := v.(*big.Int); ok {
		return signed(new(big.Int).Neg(v))
	}
	if v, ok := smallNumber(v); ok {
		return toNumber(t, -v), nil
	}
	return nil, malformed("negation of %s", t)
}

func (e *evaluator) comparison(op *Operation, env *environment) (any, error) {
	a, err := e.eval(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	b, err := e.eval(op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	if err := e.add(operationCosts[op.Code]); err != nil {
		return nil, err
	}
	t, ok := op.Operands[0].resultType().(Primitive)
	if !ok || !isPrimitive(a, t) || !isPrimitive(b, t) {
		return nil, malformed("comparison of %T and %T", a, b)
	}
	order := 0
	switch a := a.(type) {
	case *big.Int:
		order = a.Cmp(b.(*big.Int))
	case Unsigned:
		order = a.Cmp(b.(Unsigned).Int)
	default:
		x, _ := smallNumber(a)
		y, _ := smallNumber(b)
		order = cmp.Compare(x, y)
	}
	switch op.Code { //nolint:exhaustive // the caller passes comparisons only
	case Lt:
		return order < 0, nil
	case Le:
		return order <= 0, nil
	case Gt:
		return order > 0, nil
	default:
		return order >= 0, nil
	}
}

func (e *evaluator) cast(c *Cast, env *environment) (any, error) {
	v, err := e.eval(c.Input, env)
	if err != nil {
		return nil, err
	}
	toBig := c.To == BigInt || c.To == UnsignedBigInt
	cost := int64(costCast)
	if toBig {
		cost = costCastToBig
	}
	if err := e.add(cost); err != nil {
		return nil, err
	}
	small, isSmall := smallNumber(v)
	if toBig {
		switch {
		case isSmall && c.To == BigInt:
			return big.NewInt(small), nil
		case isSmall:
			return unsigned(big.NewInt(small))
		case c.To == UnsignedBigInt && isPrimitive(v, UnsignedBigInt),
			c.To == BigInt && isPrimitive(v, BigInt) && e.version.v3Tree():
			return v, nil
		}
		return nil, malformed("cast of %T to %s", v, c.To)
	}
	if c.Code == Upcast || !isSmall {
		large, ok := v.(*big.Int)
		if u, isUnsigned := v.(Unsigned); isUnsigned {
			large, ok = u.Int, true
		}
		switch {
		case c.Code == Upcast && isSmall && numberSize(v) <= numberBits(c.To):
			return toNumber(c.To, small), nil
		case c.Code == Downcast && ok && e.version.v3Tree() && large.IsInt64():
			return toNumberExact(c.To, large.Int64())
		}
		return nil, malformed("cast of %T to %s", v, c.To)
	}
	if numberSize(v) < numberBits(c.To) && c.To == Short {
		// The reference node has no case for this.
		return nil, malformed("cast of %T to %s", v, c.To)
	}
	return toNumberExact(c.To, small)
}

func numberSize(v any) int {
	switch v.(type) {
	case int8:
		return numberBits(Byte)
	case int16:
		return numberBits(Short)
	case int32:
		return numberBits(Int)
	default:
		return numberBits(Long)
	}
}
