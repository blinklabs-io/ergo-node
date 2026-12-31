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

package ledger

import (
	"math"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// ObjectType identifies a kind of object that nodes exchange.
type ObjectType byte

// The parts of a block.
const (
	TypeHeader            ObjectType = 101
	TypeBlockTransactions ObjectType = 102
	TypeADProofs          ObjectType = 104
	TypeExtension         ObjectType = 108
)

const (
	extensionKeySize = 2

	// maxExtensionSize is the size that a serialized extension may not reach.
	maxExtensionSize = 1024 * 1024
)

// SectionID returns the identifier of the section of a block. Root is the commitment
// to the section in the header.
func SectionID(t ObjectType, headerID, root crypto.Digest) crypto.Digest {
	return crypto.Blake2b256([]byte{byte(t)}, headerID[:], root[:])
}

// ReadHeader reads the header of a block.
func ReadHeader(r *codec.Reader) (*sigma.Header, error) {
	return sigma.ContinueReader(r, defaultVersion).BlockHeader()
}

// WriteHeader writes the header of a block.
func WriteHeader(w *codec.Writer, h *sigma.Header) error {
	hw := sigma.NewWriter(defaultVersion)
	if err := hw.BlockHeader(h); err != nil {
		return err
	}
	w.Bytes(hw.Result())
	return nil
}

// ADProofs is the section of a block that proves its changes to the state.
type ADProofs struct {
	HeaderID crypto.Digest
	Proof    []byte
}

// ReadADProofs reads the state change proof of a block.
func ReadADProofs(r *codec.Reader) (*ADProofs, error) {
	id, err := r.Bytes(crypto.DigestSize)
	if err != nil {
		return nil, err
	}
	n, err := r.Uint31()
	if err != nil {
		return nil, err
	}
	proof, err := r.Bytes(int(n))
	if err != nil {
		return nil, err
	}
	return &ADProofs{HeaderID: crypto.Digest(id), Proof: proof}, nil
}

// Write writes the state change proof of a block.
func (p *ADProofs) Write(w *codec.Writer) error {
	if len(p.Proof) > math.MaxInt32 {
		return malformed("proof of %d bytes", len(p.Proof))
	}
	w.Bytes(p.HeaderID[:])
	w.Uint64(uint64(len(p.Proof)))
	w.Bytes(p.Proof)
	return nil
}

// Root returns the commitment to the proof in the header.
func (p *ADProofs) Root() crypto.Digest { return crypto.Blake2b256(p.Proof) }

// ExtensionField is an entry of the extension of a block. The first byte of Key says
// what the entry is for.
type ExtensionField struct {
	Key   [extensionKeySize]byte
	Value []byte
}

// Extension is the section of a block that holds protocol parameters, links to
// earlier blocks and data that the miner added.
type Extension struct {
	HeaderID crypto.Digest
	Fields   []ExtensionField
}

// ReadExtension reads the extension of a block.
func ReadExtension(r *codec.Reader) (*Extension, error) {
	start := r.Position()
	id, err := r.Bytes(crypto.DigestSize)
	if err != nil {
		return nil, err
	}
	n, err := r.Uint16()
	if err != nil {
		return nil, err
	}
	e := &Extension{HeaderID: crypto.Digest(id)}
	for range n {
		key, err := r.Bytes(extensionKeySize)
		if err != nil {
			return nil, err
		}
		size, err := r.Byte()
		if err != nil {
			return nil, err
		}
		value, err := r.Bytes(int(size))
		if err != nil {
			return nil, err
		}
		if r.Position()-start >= maxExtensionSize {
			return nil, malformed("extension over %d bytes", maxExtensionSize)
		}
		e.Fields = append(e.Fields, ExtensionField{Key: [extensionKeySize]byte(key), Value: value})
	}
	return e, nil
}

// Write writes the extension of a block.
func (e *Extension) Write(w *codec.Writer) error {
	if len(e.Fields) > math.MaxUint16 {
		return malformed("%d extension fields", len(e.Fields))
	}
	w.Bytes(e.HeaderID[:])
	w.Uint64(uint64(len(e.Fields)))
	for _, f := range e.Fields {
		if len(f.Value) > math.MaxUint8 {
			return malformed("extension value of %d bytes", len(f.Value))
		}
		w.Bytes(f.Key[:])
		w.Byte(byte(len(f.Value))) //nolint:gosec // checked above
		w.Bytes(f.Value)
	}
	return nil
}

// Tree returns the Merkle tree over the fields. The header commits to its root.
func (e *Extension) Tree() *crypto.MerkleTree {
	leaves := make([][]byte, len(e.Fields))
	for i, f := range e.Fields {
		leaf := append([]byte{extensionKeySize}, f.Key[:]...)
		leaves[i] = append(leaf, f.Value...)
	}
	return crypto.NewMerkleTree(leaves)
}

// Tree returns the Merkle tree over the transactions. The header commits to its
// root. Block version 1 leaves out the proofs of the inputs.
func (b *BlockTransactions) Tree() *crypto.MerkleTree {
	leaves := make([][]byte, 0, 2*len(b.Transactions))
	for _, t := range b.Transactions {
		leaves = append(leaves, t.ID[:])
	}
	if b.BlockVersion != 1 {
		for _, t := range b.Transactions {
			id := t.WitnessID()
			leaves = append(leaves, id[:])
		}
	}
	return crypto.NewMerkleTree(leaves)
}
