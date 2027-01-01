// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package sigma

import (
	"math"
	"testing"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testCostLimit = 1_000_000

func emptyContext(activated byte) *Context {
	return &Context{
		Inputs:    []*Box{{BoxCandidate: BoxCandidate{Tree: &ErgoTree{}}}},
		PreHeader: &PreHeaderData{Version: int8(activated + 1), MinerKey: crypto.Generator()},
	}
}

func evaluate(root Expr, version byte, limit int64) (any, int64, error) {
	tree := &ErgoTree{Header: version, Root: root}
	return tree.Evaluate(emptyContext(version), version, limit)
}

func applied(code Opcode, t Type, operands ...Expr) Expr {
	return &Operation{Code: code, Operands: operands, typ: t}
}

func coll(t *testing.T, elem Type, items ...any) Constant {
	t.Helper()
	c, err := NewColl(elem, items)
	require.NoError(t, err)
	return Constant{CollType{elem}, c}
}

// A function that receives itself can call itself without end.
func TestEndlessRecursionFails(t *testing.T) {
	t.Parallel()
	self := FuncType{Args: []Type{Int}, Result: Int}
	again := func(id int32) Expr {
		return &Function{
			Params: []Param{{id, self}},
			Body:   &Application{&Reference{id, self}, []Expr{&Reference{id, self}}},
		}
	}
	for version := range byte(4) {
		_, _, err := evaluate(&Application{again(1), []Expr{again(2)}}, version, testCostLimit)
		require.Error(t, err)
	}
}

func TestCostLimit(t *testing.T) {
	t.Parallel()
	sum := applied(Plus, Int, Constant{Int, int32(1)}, Constant{Int, int32(2)})
	value, cost, err := evaluate(sum, 2, testCostLimit)
	require.NoError(t, err)
	assert.Equal(t, int32(3), value)
	assert.Positive(t, cost)

	for _, limit := range []int64{1, 0, -1, math.MinInt64, math.MinInt64 + 1} {
		_, _, err = evaluate(sum, 2, limit)
		require.ErrorIs(t, err, ErrCost, "limit %d", limit)
	}
	_, same, err := evaluate(sum, 2, cost/10+1)
	require.NoError(t, err)
	assert.Equal(t, cost, same)
}

// Joined collections cannot double in size without end.
func TestJoinedCollectionsAreBounded(t *testing.T) {
	t.Parallel()
	var e Expr = coll(t, Byte, int8(1))
	for id := range int32(40) {
		ref := &Reference{id, byteColl}
		e = &Block{[]*Definition{{ID: id, Value: e}}, applied(Append, byteColl, ref, ref)}
	}
	for version := range byte(4) {
		_, _, err := evaluate(e, version, 10_000)
		require.Error(t, err)
	}
}

// Blocks of the first two versions hold scripts that only the old rules accept, and
// others that only the new rules accept.
func TestRulesBeforeVersion2(t *testing.T) {
	t.Parallel()
	point := crypto.Generator()
	props := CollType{SigmaProp}
	pairs := CollType{Pair(Int, Byte)}
	asPair := &Function{
		Params: []Param{{1, Pair(Int, Byte)}},
		Body:   &Reference{1, Pair(Int, Byte)},
	}
	mapped := applied(MapCollection, pairs, coll(t, Pair(Int, Byte), Tuple{int32(1), int8(2)}), asPair)
	twoKeys := applied(Append, props, coll(t, SigmaProp, ProveDlog{point}), coll(t, SigmaProp, ProveDlog{point}))
	for name, test := range map[string]struct {
		root     Expr
		old, now bool
	}{
		"bytes combined with fewer": {
			applied(Xor, byteColl, coll(t, Byte, int8(1), int8(2)), coll(t, Byte, int8(1))), false, true,
		},
		"bytes combined with more": {
			applied(Xor, byteColl, coll(t, Byte, int8(1)), coll(t, Byte, int8(1), int8(2))), true, true,
		},
		"big integers joined with numbers": {
			applied(SizeOf, Int, applied(Append, CollType{BigInt}, coll(t, BigInt, fromSignedBytes([]byte{1})), coll(t, Short, int16(1)))), true, false,
		},
		"threshold of joined propositions": {
			applied(AtLeast, SigmaProp, Constant{Int, int32(1)}, twoKeys), false, true,
		},
		"mapped pairs joined": {applied(SizeOf, Int, applied(Append, pairs, mapped, mapped)), false, true},
		"exclusive or of no bytes": {
			applied(XorOf, Boolean, coll(t, Byte)), false, true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for version := range byte(4) {
				_, _, err := evaluate(test.root, version, testCostLimit)
				want := test.now
				if version < scriptV5 {
					want = test.old
				}
				assert.Equal(t, want, err == nil, "version %d: %v", version, err)
			}
		})
	}
}

func FuzzEvaluate(f *testing.F) {
	for _, encoded := range [][]byte{
		{0x00, 0xd1, 0x93, 0x04, 0x02, 0x04, 0x02},
		{0x00, 0xb3, 0x0e, 0x01, 0x01, 0x0e, 0x01, 0x02},
	} {
		f.Add(encoded, byte(0))
		f.Add(encoded, byte(3))
	}
	f.Fuzz(func(t *testing.T, data []byte, activated byte) {
		activated %= 4
		tree, err := NewReader(data, Version{activated, activated}).ErgoTreeOfAnyType()
		if err != nil {
			return
		}
		const limit = 10_000
		_, cost, err := tree.Evaluate(emptyContext(activated), activated, limit)
		if err == nil && cost > limit*10 {
			t.Errorf("cost %d", cost)
		}
	})
}
