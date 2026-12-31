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

	"github.com/blinklabs-io/ergo-node/crypto"
)

const (
	// maxRegister is the highest register. The first four hold the other fields of a
	// box.
	maxRegister    = 9
	firstRegister  = 4
	maxExtraValues = maxRegister - firstRegister + 1
)

// Token is an amount of a token.
type Token struct {
	ID     crypto.Digest
	Amount uint64
}

// BoxCandidate is an output of a transaction, before the transaction gives it an
// identifier.
type BoxCandidate struct {
	Value          uint64
	Tree           *ErgoTree
	CreationHeight int32
	Tokens         []Token
	// Registers holds the values of registers R4 and up without gaps. Each is a
	// Constant, a TupleOf, a Collection or the GroupGenerator operation.
	Registers []Expr
}

// Box is an output of a transaction.
type Box struct {
	BoxCandidate
	TransactionID crypto.Digest
	Index         uint16
	// Bytes holds the bytes that the box was read from, and ID is their hash.
	Bytes []byte
	ID    crypto.Digest
}

// BoxCandidate reads a box without its reference to a transaction. If tokens is not
// nil, the box names each token by its position in tokens.
func (r *Reader) BoxCandidate(tokens []crypto.Digest) (*BoxCandidate, error) {
	limit := r.Limit()
	defer r.SetLimit(limit)
	r.SetLimit(r.Position() + maxObjectSize)

	b := new(BoxCandidate)
	var err error
	if b.Value, err = r.Uint64(); err != nil {
		return nil, err
	}
	if b.Tree, err = r.ErgoTree(); err != nil {
		return nil, err
	}
	if b.CreationHeight, err = r.Uint31(); err != nil {
		return nil, err
	}
	n, err := r.Byte()
	if err != nil {
		return nil, err
	}
	for range n {
		token, err := r.token(tokens)
		if err != nil {
			return nil, err
		}
		b.Tokens = append(b.Tokens, token)
	}
	if n, err = r.Byte(); err != nil {
		return nil, err
	}
	for i := range n {
		if i >= maxExtraValues {
			return nil, malformed("box with %d registers", n)
		}
		value, err := r.EvaluatedValue()
		if err != nil {
			return nil, err
		}
		b.Registers = append(b.Registers, value)
	}
	return b, nil
}

func (r *Reader) token(tokens []crypto.Digest) (Token, error) {
	var t Token
	if tokens == nil {
		if err := r.fill(t.ID[:]); err != nil {
			return t, err
		}
	} else {
		i, err := r.Uint31()
		if err != nil {
			return t, err
		}
		if int(i) >= len(tokens) {
			return t, malformed("token %d of %d", i, len(tokens))
		}
		t.ID = tokens[i]
	}
	var err error
	t.Amount, err = r.Uint64()
	return t, err
}

// EvaluatedValue reads the value of a register or a context variable, which can only
// be an expression that needs no evaluation.
func (r *Reader) EvaluatedValue() (Expr, error) {
	e, err := r.Expr()
	if err != nil {
		return nil, err
	}
	return e, checkEvaluated(e)
}

func checkEvaluated(e Expr) error {
	switch e := e.(type) {
	case Constant:
		return checkRegisterType(e.Type)
	case *Collection:
		return checkRegisterType(e.Elem)
	case *TupleOf:
		for _, item := range e.Items {
			t := item.resultType()
			if t == nil {
				return malformed("tuple item without a type")
			}
			if err := checkRegisterType(t); err != nil {
				return err
			}
		}
		return nil
	case *Operation:
		if e.Code == GroupGenerator {
			return nil
		}
	}
	return malformed("%T is not a value", e)
}

// checkRegisterType rejects the types that protocol version 6.0 added.
func checkRegisterType(t Type) error {
	switch t := t.(type) {
	case CollType:
		return checkRegisterType(t.Elem)
	case TupleType:
		for _, item := range t.Items {
			if err := checkRegisterType(item); err != nil {
				return err
			}
		}
	case OptionType:
		return ruleErrorf(ruleRegisterType, "value of type %s", t)
	case Primitive:
		if t == HeaderT || t == UnsignedBigInt {
			return ruleErrorf(ruleRegisterType, "value of type %s", t)
		}
	}
	return nil
}

// Box reads a box.
func (r *Reader) Box() (*Box, error) {
	start := r.Position()
	candidate, err := r.BoxCandidate(nil)
	if err != nil {
		return nil, err
	}
	b := &Box{BoxCandidate: *candidate}
	if err := r.fill(b.TransactionID[:]); err != nil {
		return nil, err
	}
	if b.Index, err = r.Uint16(); err != nil {
		return nil, err
	}
	b.Bytes, err = r.since(start)
	b.ID = crypto.Blake2b256(b.Bytes)
	return b, err
}

// BoxCandidate writes a box without its reference to a transaction. Tokens that is
// not nil replaces the identifier of each token by its position.
func (w *Writer) BoxCandidate(b *BoxCandidate, tokens []crypto.Digest) error {
	if b.CreationHeight < 0 || len(b.Tokens) > math.MaxUint8 || len(b.Registers) > maxExtraValues {
		return malformed("box at height %d with %d tokens and %d registers",
			b.CreationHeight, len(b.Tokens), len(b.Registers))
	}
	w.Uint64(b.Value)
	if err := w.ErgoTree(b.Tree); err != nil {
		return err
	}
	w.Uint32(uint32(b.CreationHeight))
	w.count8(len(b.Tokens))
	for _, t := range b.Tokens {
		if tokens == nil {
			w.Bytes(t.ID[:])
		} else {
			i := slices.Index(tokens, t.ID)
			if i < 0 {
				return malformed("token %x is not in the transaction", t.ID)
			}
			w.count(i)
		}
		w.Uint64(t.Amount)
	}
	w.count8(len(b.Registers))
	return w.exprs(b.Registers)
}

// Box writes a box.
func (w *Writer) Box(b *Box) error {
	if err := w.BoxCandidate(&b.BoxCandidate, nil); err != nil {
		return err
	}
	w.Bytes(b.TransactionID[:])
	w.Uint16(b.Index)
	return nil
}
