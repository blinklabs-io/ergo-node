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
	"unicode/utf16"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// Costs of comparing two values.
const (
	costMatchType      = 1
	costEqualPrimitive = 3
	costEqualPair      = 4
	costEqualOption    = 4
	costEqualPoint     = 172
)

// equalityCost is the cost of comparing two values of a type, or two collections of
// them, whose items the reference node compares without charging for each.
type equalityCost struct {
	value int64
	coll  itemCost
}

var (
	equalityCosts = map[Primitive]equalityCost{
		Boolean:        {costEqualPrimitive, itemCost{15, 2, 128}},
		Byte:           {costEqualPrimitive, itemCost{15, 2, 128}},
		Short:          {costEqualPrimitive, itemCost{15, 2, 96}},
		Int:            {costEqualPrimitive, itemCost{15, 2, 64}},
		Long:           {costEqualPrimitive, itemCost{15, 2, 48}},
		BigInt:         {5, itemCost{15, 7, 5}},
		UnsignedBigInt: {5, itemCost{15, 7, 5}},
		GroupElement:   {costEqualPoint, itemCost{15, 5, 1}},
		AvlTree:        {6, itemCost{15, 5, 2}},
		BoxT:           {6, itemCost{15, 5, 1}},
		PreHeader:      {4, itemCost{15, 3, 1}},
		HeaderT:        {6, itemCost{15, 5, 1}},
	}
	costEqualItems = itemCost{10, 2, 1}
)

// equal compares two values and charges for it.
func (e *evaluator) equal(a, b any) (bool, error) {
	switch a := a.(type) {
	case Coll:
		return e.equalColls(a, b)
	case Tuple:
		if coll, ok := asColl(a); ok {
			return e.equalColls(coll, b)
		}
		if err := e.add(costEqualPair); err != nil {
			return false, err
		}
		pair, ok := b.(Tuple)
		if !ok || len(pair) != 2 {
			return false, nil
		}
		if same, err := e.equal(a[0], pair[0]); err != nil || !same {
			return false, err
		}
		return e.equal(a[1], pair[1])
	case Option:
		if err := e.add(costEqualOption); err != nil {
			return false, err
		}
		b, ok := b.(Option)
		if !ok || !a.Defined || !b.Defined {
			return ok && a.Defined == b.Defined, nil
		}
		return e.equal(a.Value, b.Value)
	case Proposition:
		if err := e.add(costMatchType); err != nil {
			return false, err
		}
		b, ok := b.(Proposition)
		if !ok {
			return false, nil
		}
		return e.equalPropositions(a, b)
	case string:
		if err := e.add(costMatchType); err != nil {
			return false, err
		}
		b, ok := b.(string)
		if n := utf16Length(a); !ok || n != utf16Length(b) {
			return false, nil
		} else if err := e.addItems(equalityCosts[Short].coll, n); err != nil {
			return false, err
		}
		return a == b, nil
	case UnitValue:
		_, ok := b.(UnitValue)
		return ok, nil
	}
	for t, cost := range equalityCosts {
		if isPrimitive(a, t) {
			return sameValue(a, b), e.add(cost.value)
		}
	}
	return false, malformed("comparison of %T", a)
}

func (e *evaluator) equalColls(a Coll, other any) (bool, error) {
	if err := e.add(costMatchType); err != nil {
		return false, err
	}
	b, ok := asColl(other)
	if !ok || a.Len() != b.Len() || !EqualTypes(a.Elem, b.Elem) {
		return false, nil
	}
	cost, same := costEqualItems, e.equal
	if t, ok := a.Elem.(Primitive); ok {
		if c, ok := equalityCosts[t]; ok {
			cost = c.coll
			same = func(a, b any) (bool, error) { return sameValue(a, b), nil }
		}
	}
	// The cost covers the items up to the first difference.
	for i := range a.Len() {
		equal, err := same(a.At(i), b.At(i))
		if err != nil {
			return false, err
		}
		if !equal {
			return false, e.addItems(cost, i+1)
		}
	}
	return true, e.addItems(cost, a.Len())
}

// sameValue compares values that are neither collections nor propositions. Small
// numbers of different types are the same if they are equal.
func sameValue(a, b any) bool {
	if x, ok := smallNumber(a); ok {
		y, ok := smallNumber(b)
		return ok && x == y
	}
	switch a := a.(type) {
	case bool:
		return a == b
	case *big.Int:
		b, ok := b.(*big.Int)
		return ok && a.Cmp(b) == 0
	case Unsigned:
		b, ok := b.(Unsigned)
		return ok && a.Cmp(b.Int) == 0
	case crypto.Point:
		b, ok := b.(crypto.Point)
		return ok && a.Encode() == b.Encode()
	case AvlTreeData:
		b, ok := b.(AvlTreeData)
		return ok && equalTrees(a, b)
	case *Box:
		b, ok := b.(*Box)
		return ok && a.ID == b.ID
	case *Header:
		b, ok := b.(*Header)
		return ok && a.ID == b.ID
	case *PreHeaderData:
		b, ok := b.(*PreHeaderData)
		if !ok || !sameValue(a.MinerKey, b.MinerKey) {
			return false
		}
		x, y := *a, *b
		x.MinerKey, y.MinerKey = crypto.Point{}, crypto.Point{}
		return x == y
	default:
		return false
	}
}

func equalTrees(a, b AvlTreeData) bool {
	x, y := a.ValueLength, b.ValueLength
	if (x == nil) != (y == nil) || x != nil && *x != *y {
		return false
	}
	a.ValueLength, b.ValueLength = nil, nil
	return a == b
}

func smallNumber(v any) (int64, bool) {
	switch v := v.(type) {
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	default:
		return 0, false
	}
}

func (e *evaluator) equalPropositions(a, b Proposition) (bool, error) {
	if err := e.add(costMatchType); err != nil {
		return false, err
	}
	switch a := a.(type) {
	case ProveDlog:
		b, ok := b.(ProveDlog)
		if !ok {
			return false, nil
		}
		return e.equalPoints([]crypto.Point{a.Value}, []crypto.Point{b.Value})
	case ProveDHTuple:
		b, ok := b.(ProveDHTuple)
		if !ok {
			return false, nil
		}
		return e.equalPoints([]crypto.Point{a.G, a.H, a.U, a.V}, []crypto.Point{b.G, b.H, b.U, b.V})
	case TrivialProp:
		return a == b, nil
	case And:
		if b, ok := b.(And); ok {
			return e.equalChildren(a.Children, b.Children)
		}
	case Or:
		if b, ok := b.(Or); ok {
			return e.equalChildren(a.Children, b.Children)
		}
	case Threshold:
		if b, ok := b.(Threshold); ok {
			if a.K != b.K {
				return false, nil
			}
			return e.equalChildren(a.Children, b.Children)
		}
	}
	return false, malformed("comparison of %T and %T", a, b)
}

func (e *evaluator) equalChildren(a, b []Proposition) (bool, error) {
	if len(a) != len(b) {
		return false, nil
	}
	for i := range a {
		if same, err := e.equalPropositions(a[i], b[i]); err != nil || !same {
			return false, err
		}
	}
	return true, nil
}

func (e *evaluator) equalPoints(a, b []crypto.Point) (bool, error) {
	for i := range a {
		if err := e.add(costEqualPoint); err != nil {
			return false, err
		}
		if !sameValue(a[i], b[i]) {
			return false, nil
		}
	}
	return true, nil
}

// utf16Length returns the length of a string as the reference node counts it.
func utf16Length(s string) int {
	n := 0
	for _, c := range s {
		n += utf16.RuneLen(c)
	}
	return n
}
