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
	"math/big"
	"slices"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// maxCollLength is the length of the longest collection that a script can build.
const maxCollLength = 100000

// Coll is a collection. Elem is the type that the reference node attaches to the
// collection when it builds it. Scripts that are not well typed can observe that it
// differs from the type that the script declares.
type Coll struct {
	Elem Type
	// strict collections refuse a default value of another type. The reference node
	// has a class of collections for each primitive type that does, but it uses them
	// only where the type is known when it is compiled. Collections of pairs do too,
	// unless they come from mapping another collection of pairs.
	strict bool
	// untyped collections come from joining others before script version 2. The
	// reference node cannot count their propositions.
	untyped bool
	// One of these holds the items, depending on Elem.
	bytes []byte
	bits  []bool
	items []any
}

// ByteColl returns a collection of bytes that shares memory with b.
func ByteColl(b []byte) Coll { return Coll{Elem: Byte, strict: true, bytes: b} }

// NewColl returns a collection of items, which must be values of type elem.
func NewColl(elem Type, items []any) (Coll, error) {
	c := Coll{Elem: elem, strict: isPair(elem)}
	switch elem {
	case Byte:
		c.bytes = make([]byte, len(items))
	case Boolean:
		c.bits = make([]bool, len(items))
	default:
		c.items = items
	}
	for i, item := range items {
		if !storable(item, elem) {
			return Coll{}, wrongValue(elem, item)
		}
		switch item := item.(type) {
		case int8:
			if c.bytes != nil {
				c.bytes[i] = byte(item) //nolint:gosec // reinterpreted
			}
		case bool:
			if c.bits != nil {
				c.bits[i] = item
			}
		}
	}
	return c, nil
}

// lenient returns a collection that takes a default value of any type.
func (c Coll) lenient() Coll {
	c.strict = false
	return c
}

func isPair(t Type) bool {
	tuple, ok := t.(TupleType)
	return ok && len(tuple.Items) == 2
}

// Len returns the number of items.
func (c Coll) Len() int {
	switch c.Elem {
	case Byte:
		return len(c.bytes)
	case Boolean:
		return len(c.bits)
	default:
		return len(c.items)
	}
}

// At returns an item, which must exist.
func (c Coll) At(i int) any {
	switch c.Elem {
	case Byte:
		return int8(c.bytes[i]) //nolint:gosec // reinterpreted
	case Boolean:
		return c.bits[i]
	default:
		return c.items[i]
	}
}

// Bytes returns the items of a collection of bytes. They must not be changed.
func (c Coll) Bytes() ([]byte, bool) { return c.bytes, c.Elem == Byte }

// slice returns the items from one position to another, as far as they exist.
func (c Coll) slice(from, until int) Coll {
	from = min(max(from, 0), c.Len())
	until = min(max(until, from), c.Len())
	c.strict = c.strict || isPair(c.Elem)
	switch c.Elem {
	case Byte:
		c.bytes = c.bytes[from:until]
	case Boolean:
		c.bits = c.bits[from:until]
	default:
		c.items = c.items[from:until]
	}
	return c
}

// storable reports whether the reference node can store a value in an array for
// items of a type. The array of a collection of pairs consists of an array for each
// side, so the sides count too.
func storable(v any, elem Type) bool {
	switch t := elem.(type) {
	case Primitive:
		if t == Any {
			return true
		}
		return isPrimitive(v, t)
	case CollType:
		_, ok := asColl(v)
		return ok
	case OptionType:
		_, ok := v.(Option)
		return ok
	case TupleType:
		if len(t.Items) != 2 {
			_, ok := asColl(v)
			return ok
		}
		pair, ok := v.(Tuple)
		return ok && len(pair) == 2 &&
			storable(pair[0], t.Items[0]) && storable(pair[1], t.Items[1])
	case FuncType:
		_, ok := v.(function)
		return ok
	default:
		return false
	}
}

// isPrimitive reports whether a value belongs to a type without parameters.
func isPrimitive(v any, t Primitive) bool {
	var want Primitive
	switch v.(type) {
	case bool:
		want = Boolean
	case int8:
		want = Byte
	case int16:
		want = Short
	case int32:
		want = Int
	case int64:
		want = Long
	case *big.Int:
		want = BigInt
	case Unsigned:
		want = UnsignedBigInt
	case crypto.Point:
		want = GroupElement
	case Proposition:
		want = SigmaProp
	case *Box:
		want = BoxT
	case AvlTreeData:
		want = AvlTree
	case *Header:
		want = HeaderT
	case *PreHeaderData:
		want = PreHeader
	case *Context:
		want = ContextT
	case globalObject:
		want = Global
	case string:
		want = StringT
	case UnitValue:
		want = Unit
	default:
		return false
	}
	return t == want
}

// asColl returns a value as a collection. The reference node holds a tuple that is
// not a pair as a collection of any type.
func asColl(v any) (Coll, bool) {
	switch v := v.(type) {
	case Coll:
		return v, true
	case Tuple:
		return Coll{Elem: Any, items: v}, len(v) != 2
	default:
		return Coll{}, false
	}
}

// append returns the items of c followed by those of other. The result has the item
// type of c unless c is empty. Before script version 2, v4 is set.
func (c Coll) append(other Coll, v4 bool) (Coll, error) {
	mismatch := func() error { return malformed("collections of %s and %s joined", c.Elem, other.Elem) }
	if c.strict && !bothPaired(c.Elem, other.Elem) {
		return Coll{}, mismatch()
	}
	if c.Len() == 0 {
		return other, nil
	}
	if v4 && (c.strict && isArrayType(c.Elem) && c.Elem != other.Elem || !c.strict && isPair(c.Elem)) {
		return Coll{}, mismatch()
	}
	n := c.Len() + other.Len()
	if n > maxCollLength && !v4 {
		return Coll{}, malformed("collection of %d items", n)
	}
	if !v4 && !joinable(c.Elem, other.Elem, c.strict) {
		return Coll{}, mismatch()
	}
	joined := Coll{Elem: c.Elem, strict: c.strict || isPair(c.Elem), untyped: v4}
	switch c.Elem {
	case Byte:
		joined.bytes = slices.Grow(slices.Clone(c.bytes), other.Len())
	case Boolean:
		joined.bits = slices.Grow(slices.Clone(c.bits), other.Len())
	default:
		joined.items = slices.Grow(slices.Clone(c.items), other.Len())
	}
	for i := range other.Len() {
		item := other.At(i)
		if v4 && !storableV4(item, c.Elem) || !v4 && !storable(item, c.Elem) {
			return Coll{}, wrongValue(c.Elem, item)
		}
		switch item := item.(type) {
		case int8:
			if c.Elem == Byte {
				joined.bytes = append(joined.bytes, byte(item)) //nolint:gosec // reinterpreted
				continue
			}
		case bool:
			if c.Elem == Boolean {
				joined.bits = append(joined.bits, item)
				continue
			}
		}
		joined.items = append(joined.items, item)
	}
	return joined, nil
}

// bothPaired reports whether a type has pairs wherever the other one does.
func bothPaired(a, b Type) bool {
	if !isPair(a) {
		return true
	}
	x, _ := a.(TupleType)
	y, _ := b.(TupleType)
	return isPair(b) && bothPaired(x.Items[0], y.Items[0]) && bothPaired(x.Items[1], y.Items[1])
}

// joinable reports whether the arrays that hold items of two types can be joined,
// even if they are empty. A collection of pairs has an array for each side.
func joinable(a, b Type, strict bool) bool {
	if strict && isPair(a) && isPair(b) {
		x, _ := a.(TupleType)
		y, _ := b.(TupleType)
		return joinable(x.Items[0], y.Items[0], true) && joinable(x.Items[1], y.Items[1], true)
	}
	return !isArrayType(a) && !isArrayType(b) || a == b
}

// storableV4 is storable for the arrays that hold joined collections before script
// version 2. Those take every value that is not in an array of numbers or booleans.
func storableV4(v any, elem Type) bool {
	if isPair(elem) {
		pair, ok := v.(Tuple)
		t, _ := elem.(TupleType)
		return ok && len(pair) == 2 && storableV4(pair[0], t.Items[0]) && storableV4(pair[1], t.Items[1])
	}
	return !isArrayType(elem) || storable(v, elem)
}

// isArrayType reports whether the reference node stores items of a type without a
// reference to each, in an array that holds nothing else.
func isArrayType(t Type) bool {
	p, ok := t.(Primitive)
	return ok && p >= Boolean && p <= Long
}
