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

package avltree

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Prover holds a whole tree and proves the operations on it.
type Prover struct {
	tree tree
	// proven is the tree that the next proof starts from.
	proven *node
	// directions holds a bit for each step down the tree, which is set if it goes left.
	directions []byte
	// position, lastRight and replayed count these bits.
	position, lastRight, replayed int
	// found is set below the internal node with the key of the operation.
	found bool
}

// NewProver starts with an empty tree.
func NewProver(c Config) (*Prover, error) {
	if c.KeyLength <= 0 || c.FixedValueLength && c.ValueLength < 0 {
		return nil, fmt.Errorf("invalid lengths in %+v", c)
	}
	valueLength := int32(0)
	if c.FixedValueLength {
		valueLength = c.ValueLength
	}
	root := &node{
		kind:   leafNode,
		key:    make([]byte, c.KeyLength),
		value:  make([]byte, valueLength),
		next:   bytes.Repeat([]byte{math.MaxUint8}, int(c.KeyLength)),
		shared: true,
	}
	p := &Prover{proven: root}
	p.tree = tree{Config: c, guide: p, root: root}
	return p, nil
}

// Digest returns the digest of the tree.
func (p *Prover) Digest() [DigestSize]byte { return p.tree.digest() }

// Perform runs an operation. It returns the value of the key before it, if the key
// existed. An operation that fails changes nothing and is not part of the proof.
func (p *Prover) Perform(op Operation) (value []byte, found bool, err error) {
	start := p.position
	p.replayed = start
	old, err := p.tree.perform(op.clone())
	p.found = false
	if err != nil {
		p.position = start
		p.directions = p.directions[:(start+7)/8]
		if start%8 != 0 {
			p.directions[len(p.directions)-1] &= 1<<(start%8) - 1
		}
		return nil, false, err
	}
	value, found = result(old)
	return value, found, nil
}

// Proof returns a proof of the operations since the last one.
func (p *Prover) Proof() []byte {
	k := packer{fixedValues: p.tree.FixedValueLength}
	k.pack(p.proven)
	share(p.tree.root)
	proof := append(append(k.out, packedEnd), p.directions...)
	p.proven = p.tree.root
	p.directions, p.position = nil, 0
	return proof
}

// packer writes the nodes that operations visited.
type packer struct {
	out         []byte
	fixedValues bool
	afterLeaf   bool
}

func (k *packer) pack(n *node) {
	if !n.visited {
		label := n.hash()
		k.out = append(append(k.out, packedLabel), label[:]...)
		k.afterLeaf = false
		return
	}
	n.visited = false
	if n.kind == internalNode {
		k.pack(n.left)
		k.pack(n.right)
		k.out = append(k.out, byte(n.balance)) //nolint:gosec // its bits
		return
	}
	k.out = append(k.out, packedLeaf)
	if !k.afterLeaf {
		k.out = append(k.out, n.key...)
	}
	k.out = append(k.out, n.next...)
	if !k.fixedValues {
		k.out = binary.BigEndian.AppendUint32(k.out, uint32(len(n.value))) //nolint:gosec // far below 4 GiB
	}
	k.out = append(k.out, n.value...)
	k.afterLeaf = true
}

// share marks the new nodes as part of the tree that the next proof starts from.
func share(n *node) {
	if n.shared {
		return
	}
	n.shared, n.visited = true, false
	if n.kind == internalNode {
		share(n.left)
		share(n.right)
	}
}

func (p *Prover) goLeft(key []byte, n *node) (bool, error) {
	left := true
	if !p.found {
		switch c := bytes.Compare(key, n.key); {
		case c == 0:
			// The leaf is the first one to the right.
			p.found = true
			p.lastRight = p.position
			left = false
		case c > 0:
			left = false
		}
	}
	if p.position%8 == 0 {
		p.directions = append(p.directions, 0)
	}
	if left {
		p.directions[p.position/8] |= 1 << (p.position % 8)
	}
	p.position++
	return left, nil
}

func (p *Prover) matches([]byte, *node) (bool, error) { return p.found, nil }

func (p *Prover) replay() (int, error) {
	i := p.replayed
	p.replayed++
	if i == p.lastRight {
		return 0, nil
	}
	if i >= p.position {
		return 0, errors.New("no more directions")
	}
	if p.directions[i/8]&(1<<(i%8)) == 0 {
		return 1, nil
	}
	return -1, nil
}
