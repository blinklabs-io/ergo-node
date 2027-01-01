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
	"bytes"
	"errors"
	"fmt"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/decred/base58"
)

// ErrAddress reports text that is not an address on a network, or a script without
// one.
var ErrAddress = errors.New("invalid address")

// AddressType says how the content of an address leads to a script.
type AddressType byte

const (
	// PayToPublicKey addresses hold a group element.
	PayToPublicKey AddressType = 1
	// PayToScriptHash addresses hold the hash of a script that the spender shows.
	PayToScriptHash AddressType = 2
	// PayToScript addresses hold a script.
	PayToScript AddressType = 3
)

const (
	addressChecksumSize = 4
	scriptHashSize      = 24
	scriptHashVariable  = 126

	// testnetPrefix is the lowest value of the first byte of an address that does
	// not belong to the main network.
	testnetPrefix = 16
)

// addressVersion is the context in which the scripts of addresses are read.
var addressVersion = Version{Activated: 1, Tree: 1}

// Address is a short form of a script for people. It is not tied to a network.
type Address struct {
	Type AddressType
	// Content is what the text of the address encodes.
	Content []byte
	tree    *ErgoTree
}

// Tree returns the script that the address stands for.
func (a *Address) Tree() *ErgoTree { return a.tree }

// ParseAddress reads the text of an address. Prefix identifies the network.
func ParseAddress(prefix byte, text string) (*Address, error) {
	data := base58.Decode(text)
	if len(data) <= addressChecksumSize {
		return nil, fmt.Errorf("%w: %q", ErrAddress, text)
	}
	body, checksum := data[:len(data)-addressChecksumSize], data[len(data)-addressChecksumSize:]
	if first := int8(body[0]); prefix < testnetPrefix != (first < testnetPrefix) || first == testnetPrefix { //nolint:gosec // signed in the reference node
		return nil, fmt.Errorf("%w: %q belongs to another network", ErrAddress, text)
	}
	if want := crypto.Blake2b256(body); !bytes.Equal(checksum, want[:addressChecksumSize]) {
		return nil, fmt.Errorf("%w: checksum of %q", ErrAddress, text)
	}
	a := &Address{Type: AddressType(body[0] - prefix), Content: body[1:]}
	r := NewReader(a.Content, addressVersion)
	var err error
	switch a.Type {
	case PayToPublicKey:
		var key crypto.Point
		if key, err = crypto.ReadPoint(r.Reader); err == nil {
			a.tree, err = publicKeyTree(key)
		}
	case PayToScriptHash:
		if len(a.Content) != scriptHashSize {
			return nil, fmt.Errorf("%w: script hash of %d bytes", ErrAddress, len(a.Content))
		}
		a.tree, err = scriptHashTree(a.Content)
	case PayToScript:
		a.tree, err = r.ErgoTree()
	default:
		return nil, fmt.Errorf("%w: type %d", ErrAddress, a.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAddress, err)
	}
	return a, nil
}

// AddressOf returns the address of a script. The address of a public key or script
// hash can stand for another script than t, because it does not keep the header.
func AddressOf(t *ErgoTree) (*Address, error) {
	if t.Root == nil {
		return nil, fmt.Errorf("%w: unreadable script", ErrAddress)
	}
	if c, ok := t.Root.(Constant); ok {
		if key, ok := c.Value.(ProveDlog); ok {
			encoded := key.Value.Encode()
			tree, err := publicKeyTree(key.Value)
			return &Address{Type: PayToPublicKey, Content: encoded[:], tree: tree}, err
		}
	}
	if hash, ok := scriptHash(t.Root); ok {
		tree, err := scriptHashTree(hash)
		return &Address{Type: PayToScriptHash, Content: hash, tree: tree}, err
	}
	if t.Root.resultType() != SigmaProp {
		return nil, fmt.Errorf("%w: script is not a proposition", ErrAddress)
	}
	w := NewWriter(addressVersion)
	if err := w.ErgoTree(t); err != nil {
		return nil, err
	}
	return &Address{Type: PayToScript, Content: w.Result(), tree: t}, nil
}

// Encode returns the text of the address on a network.
func (a *Address) Encode(prefix byte) string {
	data := append([]byte{prefix + byte(a.Type)}, a.Content...)
	checksum := crypto.Blake2b256(data)
	return base58.Encode(append(data, checksum[:addressChecksumSize]...))
}

func publicKeyTree(key crypto.Point) (*ErgoTree, error) {
	return assembleTree(Constant{Type: SigmaProp, Value: ProveDlog{key}})
}

// scriptHashTree returns the script that runs the one in a context variable if it
// has the hash.
func scriptHashTree(hash []byte) (*ErgoTree, error) {
	op := func(code Opcode, operands ...Expr) Expr { return &Operation{Code: code, Operands: operands} }
	script := op(OptionGet, &ContextVar{Code: GetVar, ID: scriptHashVariable, Type: CollType{Byte}})
	digest := op(CalcBlake2b256, script)
	prefix := op(Slice, digest, Constant{Int, int32(0)}, Constant{Int, int32(scriptHashSize)})
	matches := op(Eq, prefix, Constant{CollType{Byte}, ByteColl(hash)})
	return assembleTree(op(SigmaAnd,
		op(BoolToSigmaProp, matches),
		&ContextVar{Code: DeserializeContext, ID: scriptHashVariable, Type: SigmaProp}))
}

// assembleTree reads the script back, which computes its types.
func assembleTree(root Expr) (*ErgoTree, error) {
	w := NewWriter(addressVersion)
	if err := w.ErgoTree(&ErgoTree{Root: root}); err != nil {
		return nil, err
	}
	return NewReader(w.Result(), addressVersion).ErgoTree()
}

// scriptHash returns the hash in a script that scriptHashTree makes.
func scriptHash(root Expr) ([]byte, bool) {
	and, ok := operands(root, SigmaAnd, 2)
	if !ok {
		return nil, false
	}
	if run, ok := and[1].(*ContextVar); !ok || run.Code != DeserializeContext ||
		run.ID != scriptHashVariable || run.Type != SigmaProp {
		return nil, false
	}
	matches, ok := operands(and[0], BoolToSigmaProp, 1)
	if !ok {
		return nil, false
	}
	sides, ok := operands(matches[0], Eq, 2)
	if !ok {
		return nil, false
	}
	slice, ok := operands(sides[0], Slice, 3)
	if !ok || slice[1] != (Constant{Int, int32(0)}) || slice[2] != (Constant{Int, int32(scriptHashSize)}) {
		return nil, false
	}
	// The reference node accepts either hash function here.
	if digest, ok := slice[0].(*Operation); !ok || digest.Code != CalcBlake2b256 && digest.Code != CalcSha256 {
		return nil, false
	}
	hash, ok := sides[1].(Constant)
	if !ok {
		return nil, false
	}
	content, ok := hash.Value.(Coll)
	if !ok {
		return nil, false
	}
	return content.Bytes()
}

func operands(e Expr, code Opcode, n int) ([]Expr, bool) {
	o, ok := e.(*Operation)
	if !ok || o.Code != code || len(o.Operands) != n {
		return nil, false
	}
	return o.Operands, true
}
