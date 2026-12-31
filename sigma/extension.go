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
	"math"
	"slices"
)

// ContextVariable is a value that the spender of a box gives to its script.
type ContextVariable struct {
	ID    int8
	Value Expr
}

// ContextExtension holds the context variables of an input.
type ContextExtension []ContextVariable

// maxInsertionOrder is the size up to which a Scala map keeps the order in which its
// entries were added.
const maxInsertionOrder = 4

// ContextExtension reads context variables. It returns them in the order in which
// the reference node writes them again, because transaction identifiers depend on
// that order.
func (r *Reader) ContextExtension() (ContextExtension, error) {
	n, err := r.int8()
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, malformed("%d context variables", n)
	}
	var x ContextExtension
	for range n {
		id, err := r.int8()
		if err != nil {
			return nil, err
		}
		if id < 0 {
			return nil, malformed("context variable %d", id)
		}
		value, err := r.EvaluatedValue()
		if err != nil {
			return nil, err
		}
		x = x.set(id, value)
	}
	return x, nil
}

// set replaces the value of a variable in place or adds the variable.
func (x ContextExtension) set(id int8, value Expr) ContextExtension {
	for i := range x {
		if x[i].ID == id {
			x[i].Value = value
			return x
		}
	}
	x = append(x, ContextVariable{id, value})
	if len(x) > maxInsertionOrder {
		slices.SortFunc(x, func(a, b ContextVariable) int {
			return int(scalaHashOrder(a.ID)) - int(scalaHashOrder(b.ID))
		})
	}
	return x
}

// scalaHashOrder returns the rank of a key in the iteration order of an immutable
// hash map of Scala 2.12. The map is a tree that branches on five bits of the mixed
// hash at a time, from the lowest bits up. Three levels tell all 128 keys apart.
func scalaHashOrder(id int8) uint16 {
	h := uint32(id) //nolint:gosec // not negative
	h += ^(h << 9)
	h ^= h >> 14
	h += h << 4
	h ^= h >> 10
	return uint16((h&31)<<10 | (h>>5&31)<<5 | h>>10&31) //nolint:gosec // fifteen bits
}

// ContextExtension writes context variables in the order that ContextExtension of
// Reader returns, so the bytes do not change once they have been read.
func (w *Writer) ContextExtension(variables ContextExtension) error {
	var x ContextExtension
	for _, v := range variables {
		x = x.set(v.ID, v.Value)
	}
	if len(x) > math.MaxInt8 {
		return malformed("%d context variables", len(x))
	}
	w.count8(len(x))
	for _, v := range x {
		w.int8(v.ID)
		if err := w.Expr(v.Value); err != nil {
			return err
		}
	}
	return nil
}
