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
	"errors"
	"fmt"
	"math"
)

// costScale is the number of cost units of the evaluator in one unit of block cost.
const costScale = 10

// ErrCost reports a script that costs more than its limit.
var ErrCost = errors.New("cost limit exceeded")

// meter adds up the cost of a script.
type meter struct{ total, limit int64 }

// newMeter returns a meter for a limit in units of block cost. A negative limit is the
// same as zero.
func newMeter(limit int64) meter {
	return meter{limit: max(0, min(limit, math.MaxInt32/costScale)) * costScale}
}

func (m *meter) add(cost int64) error {
	m.total += cost
	if m.total > m.limit {
		return fmt.Errorf("%w: %d of %d", ErrCost, m.total, m.limit)
	}
	return nil
}

// itemCost is the cost of an operation that handles a number of items.
type itemCost struct{ base, chunk, chunkSize int64 }

func (m *meter) addItems(c itemCost, n int) error {
	// The division truncates, so an operation on nothing costs a chunk unless a
	// chunk is a single item.
	return m.add(c.base + c.chunk*((int64(n)-1)/c.chunkSize+1))
}

// Costs of expressions that are not operations.
const (
	costConstant     = 5
	costPlaceholder  = 1
	costReference    = 5
	costFunction     = 5
	costBind         = 5
	costApply        = 30
	costTuple        = 15
	costCollection   = 20
	costField        = 10
	costCast         = 10
	costCastToBig    = 30
	costGetVar       = 10
	costReadRegister = 50
)

// operationCosts holds the cost of operations that always cost the same.
var operationCosts = map[Opcode]int64{
	GroupGenerator:        10,
	Height:                26,
	Inputs:                10,
	Outputs:               10,
	Self:                  10,
	LastBlockUtxoRootHash: 15,
	MinerPubkey:           20,
	ContextOp:             1,
	GlobalOp:              5,
	If:                    10,
	LogicalNot:            15,
	BinOr:                 20,
	BinAnd:                20,
	BinXor:                20,
	Lt:                    20,
	Le:                    20,
	Gt:                    20,
	Ge:                    20,
	Negation:              30,
	SizeOf:                14,
	ByIndex:               30,
	OptionGet:             15,
	OptionGetOrElse:       20,
	OptionIsDefined:       10,
	ExtractAmount:         8,
	ExtractScriptBytes:    10,
	ExtractBytes:          12,
	ExtractBytesWithNoRef: 12,
	ExtractID:             12,
	ExtractCreationInfo:   16,
	BoolToSigmaProp:       15,
	CreateProveDlog:       10,
	CreateProveDHTuple:    20,
	LongToByteArray:       17,
	ByteArrayToLong:       16,
	ByteArrayToBigInt:     30,
	DecodePoint:           300,
	Exponentiate:          900,
	MultiplyGroup:         40,
}

// arithmeticCosts holds the cost of arithmetic, which is higher for BigInt.
var arithmeticCosts = map[Opcode]struct{ small, big int64 }{
	Plus:     {15, 20},
	Minus:    {15, 20},
	Multiply: {15, 25},
	Division: {15, 25},
	Modulo:   {15, 25},
	Min:      {5, 10},
	Max:      {5, 10},
}

var (
	costBlock = itemCost{1, 1, 10}

	// operationItemCosts holds the cost of operations that depends on the number of
	// items they handle.
	operationItemCosts = map[Opcode]itemCost{
		MapCollection:  {20, 1, 10},
		Filter:         {20, 1, 10},
		Exists:         {3, 1, 10},
		ForAll:         {3, 1, 10},
		Fold:           {3, 1, 10},
		Append:         {20, 2, 100},
		Slice:          {10, 2, 100},
		AllOf:          {10, 5, 32},
		AnyOf:          {5, 5, 64},
		XorOf:          {20, 5, 32},
		AtLeast:        {20, 3, 5},
		SigmaAnd:       {10, 2, 1},
		SigmaOr:        {10, 2, 1},
		SigmaPropBytes: {35, 6, 1},
		Xor:            {10, 2, 128},
		CalcBlake2b256: {20, 7, 128},
		CalcSha256:     {80, 8, 64},
	}
)
