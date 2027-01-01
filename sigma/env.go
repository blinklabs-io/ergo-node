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

import "math/bits"

// environment maps the identifiers of definitions and parameters to their values.
// Adding to it leaves the original unchanged, because a function keeps the
// environment that it is created in. It is a binary tree that branches on the
// highest bit in which the keys below it differ.
type environment struct {
	key   uint32
	value any
	// branch is the bit that tells the subtrees apart, or zero in a leaf.
	branch      uint32
	zeros, ones *environment
}

func (e *environment) get(id int32) (any, bool) {
	key := uint32(id) //nolint:gosec // reinterpreted
	for e != nil && e.branch != 0 {
		e = e.child(key)
	}
	if e == nil || e.key != key {
		return nil, false
	}
	return e.value, true
}

func (e *environment) child(key uint32) *environment {
	if key&e.branch != 0 {
		return e.ones
	}
	return e.zeros
}

func (e *environment) with(id int32, value any) *environment {
	leaf := &environment{key: uint32(id), value: value} //nolint:gosec // reinterpreted
	if e == nil {
		return leaf
	}
	return e.insert(leaf)
}

// insert adds a leaf. The key of a branch is that of any leaf below it.
func (e *environment) insert(leaf *environment) *environment {
	difference := e.key ^ leaf.key
	if bits.Len32(difference) > bits.Len32(e.branch) {
		branch := uint32(1) << (bits.Len32(difference) - 1)
		n := &environment{key: leaf.key, branch: branch, zeros: e, ones: leaf}
		if leaf.key&branch == 0 {
			n.zeros, n.ones = leaf, e
		}
		return n
	}
	if e.branch == 0 {
		return leaf
	}
	n := *e
	if leaf.key&e.branch != 0 {
		n.ones = e.ones.insert(leaf)
	} else {
		n.zeros = e.zeros.insert(leaf)
	}
	return &n
}
