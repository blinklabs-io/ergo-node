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

import "github.com/blinklabs-io/ergo-node/crypto"

// Context is what a script can read about the transaction that runs it and about the
// chain.
type Context struct {
	// Inputs, DataInputs and Outputs are the boxes of the transaction. Self is the
	// position in Inputs of the box whose script runs.
	Inputs     []*Box
	DataInputs []*Box
	Outputs    []*Box
	Self       int
	// Extension holds the variables of the input that spends the box, and
	// InputExtensions those of every input.
	Extension       ContextExtension
	InputExtensions []ContextExtension
	// Headers holds the latest headers, starting with the parent of the block.
	Headers []*Header
	// PreHeader is required.
	PreHeader *PreHeaderData
	// StateRoot is the state after the parent of the block.
	StateRoot AvlTreeData
}

// PreHeaderData holds the fields of a block header that are known before the block
// is mined.
type PreHeaderData struct {
	Version   int8
	ParentID  crypto.Digest
	Timestamp uint64
	NBits     uint32
	Height    int32
	MinerKey  crypto.Point
	Votes     [3]byte
}

// globalObject is the value that holds the global methods.
type globalObject struct{}

// extraValue returns the type and the value of an expression that can be in a
// register or a context variable.
func extraValue(e Expr) (Type, any, error) {
	switch e := e.(type) {
	case Constant:
		return e.Type, e.Value, nil
	case *Operation:
		if e.Code == GroupGenerator {
			return GroupElement, crypto.Generator(), nil
		}
	case *Collection:
		items, err := extraValues(e.Items)
		if err != nil {
			return nil, nil, err
		}
		value, err := NewColl(e.Elem, items)
		return CollType{e.Elem}, value, err
	case *TupleOf:
		// The reference node keeps a tuple that is written as an expression as a
		// collection, even if it is a pair.
		items, err := extraValues(e.Items)
		return e.resultType(), Coll{Elem: Any, items: items}, err
	}
	return nil, nil, malformed("%T is not a value", e)
}

func extraValues(exprs []Expr) ([]any, error) {
	values := make([]any, len(exprs))
	for i, e := range exprs {
		var err error
		if _, values[i], err = extraValue(e); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// variable returns a context variable as an optional value of a type.
func (c *Context) variable(id int8, t Type) (any, error) {
	for _, v := range c.Extension {
		if v.ID == id {
			return optionOfType(v.Value, t)
		}
	}
	return Option{}, nil
}

// register returns a register of a box as an optional value of a type.
func (b *Box) register(id int8, t Type) (any, error) {
	if id < 0 || id > maxRegister {
		return Option{}, nil
	}
	if err := b.checkRegisters(); err != nil {
		return nil, err
	}
	if id >= firstRegister {
		if i := int(id) - firstRegister; i < len(b.Registers) {
			return optionOfType(b.Registers[i], t)
		}
		return Option{}, nil
	}
	c := Constant{}
	switch id {
	case 0:
		c = Constant{Long, int64(b.Value)} //nolint:gosec // signed in scripts
	case 1:
		c = Constant{byteColl, ByteColl(b.Tree.Bytes).lenient()}
	case 2:
		c = Constant{CollType{Pair(byteColl, Long)}, b.tokens()}
	case 3:
		c = Constant{creationInfo, b.creationInfo()}
	}
	return optionOfType(c, t)
}

// checkRegisters fails if the reference node cannot represent the value of some
// register. It then cannot read any register of the box.
func (b *Box) checkRegisters() error {
	for i, e := range b.Registers {
		if t := e.resultType(); t == nil || !hasRuntimeType(t) {
			return malformed("register %d of type %v", firstRegister+i, t)
		}
	}
	return nil
}

func optionOfType(e Expr, want Type) (any, error) {
	t, value, err := extraValue(e)
	if err != nil {
		return nil, err
	}
	if t == nil || !EqualTypes(t, want) {
		return nil, malformed("value of type %v instead of %s", t, want)
	}
	return Option{Defined: true, Value: value}, nil
}

func (b *Box) tokens() Coll {
	items := make([]any, len(b.Tokens))
	for i, token := range b.Tokens {
		items[i] = Tuple{ByteColl(token.ID[:]), int64(token.Amount)} //nolint:gosec // signed in scripts
	}
	return Coll{Elem: Pair(byteColl, Long), items: items}
}

// creationInfo returns the height that the box declares, and the identifier of the
// transaction followed by the position of the box in it.
func (b *Box) creationInfo() Tuple {
	reference := append(b.TransactionID[:len(b.TransactionID):len(b.TransactionID)], byte(b.Index>>8), byte(b.Index)) //nolint:gosec // both bytes
	return Tuple{b.CreationHeight, ByteColl(reference).lenient()}
}
