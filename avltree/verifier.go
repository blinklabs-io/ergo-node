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

	"github.com/blinklabs-io/ergo-node/crypto"
)

// A proof lists the nodes of a tree with children before their parents. Every byte that
// is not one of these is the balance of an internal node.
const (
	packedLeaf  = 2
	packedLabel = 3
	packedEnd   = 4
)

const maxValueLength = 4 * 1024 * 1024

var (
	// ErrProof reports a proof that does not belong to the digest, or an operation after
	// one that failed.
	ErrProof = errors.New("invalid proof")
	// ErrHeight reports a tree whose height does not fit in a digest. Only an invalid
	// proof leads to one.
	ErrHeight = errors.New("invalid tree height")
)

// Limits bounds the size of a proof by the operations that it is for.
type Limits struct {
	Operations int32
	// Removals is the number of operations that can remove a key.
	Removals int32
}

// Verifier checks operations on a tree of which it knows the digest.
type Verifier struct {
	tree  tree
	proof []byte
	// position, lastRight and replayed count bits of the proof. The bits after the
	// nodes say where each operation goes left.
	position, lastRight, replayed int
}

// NewVerifier starts from the digest of a tree and a proof for the operations on it.
// Limits may be nil.
func NewVerifier(c Config, digest, proof []byte, limits *Limits) (*Verifier, error) {
	if c.KeyLength <= 0 || c.FixedValueLength && c.ValueLength < 0 || len(digest) != DigestSize {
		return nil, ErrProof
	}
	v := &Verifier{proof: bytes.Clone(proof)}
	v.tree = tree{Config: c, guide: v, height: int(digest[DigestSize-1])}
	maxNodes := int32(math.MaxInt32)
	if limits != nil {
		maxNodes = limits.nodes(int32(digest[DigestSize-1]))
	}
	root, size, err := unpack(c, v.proof, maxNodes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProof, err)
	}
	if label := root.hash(); !bytes.Equal(label[:], digest[:crypto.DigestSize]) {
		return nil, fmt.Errorf("%w: it is for another tree", ErrProof)
	}
	v.tree.root = root
	v.position = size * 8
	return v, nil
}

// nodes returns the most nodes that a proof can have. Its arithmetic is 32-bit as in the
// reference implementation.
func (l Limits) nodes(height int32) int32 {
	log := int32(0)
	for n := int64(1); n < int64(l.Operations); n *= 2 {
		log++
	}
	highest := 1 + max(height, log)
	highest += highest / 2
	return (l.Operations+l.Removals)*(2*height+1) + l.Removals*highest + 1
}

// unpack rebuilds the tree in a proof and returns the size of its encoding.
func unpack(c Config, proof []byte, maxNodes int32) (*node, int, error) {
	rest := proof
	take := func(n int64) ([]byte, error) {
		if n > int64(len(rest)) {
			return nil, errors.New("unexpected end")
		}
		b := rest[:n:n]
		rest = rest[n:]
		return b, nil
	}
	var stack []*node
	var previous *node
	for count := int32(1); ; count++ {
		kind, err := take(1)
		if err != nil {
			return nil, 0, err
		}
		if kind[0] == packedEnd {
			break
		}
		if count > maxNodes {
			return nil, 0, errors.New("too many nodes")
		}
		switch kind[0] {
		case packedLabel:
			label, err := take(crypto.DigestSize)
			if err != nil {
				return nil, 0, err
			}
			stack = append(stack, &node{kind: labelNode, labeled: true, label: crypto.Digest(label)})
			previous = nil
		case packedLeaf:
			leaf, err := unpackLeaf(c, previous, take)
			if err != nil {
				return nil, 0, err
			}
			stack = append(stack, leaf)
			previous = leaf
		default:
			if len(stack) < 2 {
				return nil, 0, errors.New("node without children")
			}
			children := stack[len(stack)-2:]
			n := &node{
				kind: internalNode, left: children[0], right: children[1],
				balance: int8(kind[0]), //nolint:gosec // its bits
			}
			// A proof can describe a deep tree, so do not leave this to recursion.
			n.hash()
			stack = append(stack[:len(stack)-2], n)
		}
	}
	if len(stack) != 1 {
		return nil, 0, fmt.Errorf("%d trees", len(stack))
	}
	return stack[0], len(proof) - len(rest), nil
}

func unpackLeaf(c Config, previous *node, take func(int64) ([]byte, error)) (*node, error) {
	leaf := &node{kind: leafNode}
	var err error
	// Only the first of several leaves in a row has its key.
	if previous != nil {
		leaf.key = previous.next
	} else if leaf.key, err = take(int64(c.KeyLength)); err != nil {
		return nil, err
	}
	if leaf.next, err = take(int64(c.KeyLength)); err != nil {
		return nil, err
	}
	length := c.ValueLength
	if !c.FixedValueLength {
		b, err := take(4)
		if err != nil {
			return nil, err
		}
		length = int32(binary.BigEndian.Uint32(b)) //nolint:gosec // signed
	}
	if length < 0 || length > maxValueLength {
		return nil, fmt.Errorf("value of %d bytes", length)
	}
	leaf.value, err = take(int64(length))
	return leaf, err
}

// Digest returns the digest of the tree after the operations. It fails if one of them
// did.
func (v *Verifier) Digest() ([DigestSize]byte, error) {
	if v.tree.root == nil {
		return [DigestSize]byte{}, ErrProof
	}
	if v.tree.height < 0 || v.tree.height > math.MaxUint8 {
		return [DigestSize]byte{}, ErrHeight
	}
	return v.tree.digest(), nil
}

// Perform checks an operation. It returns the value of the key before it, if the key
// existed. After a failure every other operation fails too.
func (v *Verifier) Perform(op Operation) (value []byte, found bool, err error) {
	if v.tree.root == nil {
		return nil, false, ErrProof
	}
	v.replayed = v.position
	old, err := v.tree.perform(op.clone())
	if err != nil {
		v.tree.root = nil
		return nil, false, err
	}
	value, found = result(old)
	return value, found, nil
}

func (v *Verifier) bit(i int) (bool, error) {
	if i/8 >= len(v.proof) {
		return false, errors.New("proof has no more directions")
	}
	return v.proof[i/8]&(1<<(i%8)) != 0, nil
}

func (v *Verifier) goLeft([]byte, *node) (bool, error) {
	left, err := v.bit(v.position)
	if err != nil {
		return false, err
	}
	if !left {
		v.lastRight = v.position
	}
	v.position++
	return left, nil
}

func (v *Verifier) matches(key []byte, leaf *node) (bool, error) {
	c := bytes.Compare(key, leaf.key)
	if c < 0 || c > 0 && bytes.Compare(key, leaf.next) >= 0 {
		return false, errors.New("proof leads to another key")
	}
	return c == 0, nil
}

// replay finds the key at the last step to the right. All steps after it go left.
func (v *Verifier) replay() (int, error) {
	i := v.replayed
	v.replayed++
	if i == v.lastRight {
		return 0, nil
	}
	left, err := v.bit(i)
	if err != nil {
		return 0, err
	}
	if !left && i < v.lastRight {
		return 1, nil
	}
	return -1, nil
}
