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

package crypto

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// ErrMerkleProof reports bytes that are not a Merkle proof.
var ErrMerkleProof = errors.New("invalid Merkle proof")

// ErrMerkleIndex reports leaves that a tree does not have.
var ErrMerkleIndex = errors.New("no such Merkle tree leaf")

var (
	leafPrefix = []byte{0}
	nodePrefix = []byte{1}
)

func hashNode(left, right []byte) Digest { return Blake2b256(nodePrefix, left, right) }

// MerkleTree is the tree that block headers commit to. A node without a right
// child hashes an empty string in its place, and a single leaf still has a node
// above it.
type MerkleTree struct {
	leaves [][]byte
	// levels runs from the leaf hashes to the root. It is empty without leaves.
	levels [][]Digest
}

// NewMerkleTree builds a tree over leaves, which it keeps.
func NewMerkleTree(leaves [][]byte) *MerkleTree {
	t := &MerkleTree{leaves: leaves}
	if len(leaves) == 0 {
		return t
	}
	level := make([]Digest, len(leaves))
	for i, leaf := range leaves {
		level[i] = Blake2b256(leafPrefix, leaf)
	}
	t.levels = append(t.levels, level)
	for len(level) > 1 || len(t.levels) == 1 {
		next := make([]Digest, (len(level)+1)/2)
		for i := range next {
			next[i] = hashNode(level[2*i][:], sibling(level, 2*i))
		}
		t.levels = append(t.levels, next)
		level = next
	}
	return t
}

// sibling returns the hash paired with node i of a level. It is empty for the
// last node of an odd level.
func sibling(level []Digest, i int) []byte {
	if i ^= 1; i < len(level) {
		return level[i][:]
	}
	return nil
}

// Root returns the root hash. For a tree without leaves it is the hash of an
// empty string.
func (t *MerkleTree) Root() Digest {
	if len(t.levels) == 0 {
		return Blake2b256()
	}
	return t.levels[len(t.levels)-1][0]
}

// Proof proves that leaf i is in the tree.
//
// The reference node miscounts the leaves of a tree in which some are equal,
// as witness identifiers often are, and can then produce a proof that does not
// verify or none at all. This does not.
func (t *MerkleTree) Proof(i int) (MerkleProof, error) {
	if i < 0 || i >= len(t.leaves) {
		return MerkleProof{}, fmt.Errorf("%w: %d of %d", ErrMerkleIndex, i, len(t.leaves))
	}
	p := MerkleProof{Leaf: slices.Clone(t.leaves[i])}
	for _, level := range t.levels[:len(t.levels)-1] {
		p.Levels = append(p.Levels, MerkleLevel{Sibling: slices.Clone(sibling(level, i)), Right: i%2 == 1})
		i /= 2
	}
	return p, nil
}

// MerkleProof proves that one leaf is in a tree.
type MerkleProof struct {
	Leaf []byte
	// Levels runs from the leaf to the root.
	Levels []MerkleLevel
}

// MerkleLevel is one step of a proof.
type MerkleLevel struct {
	// Sibling is empty where the tree has no node.
	Sibling []byte
	// Right says that the proven node, not its sibling, is the right child.
	Right bool
}

// Verify reports whether the proof leads to root.
func (p MerkleProof) Verify(root Digest) bool {
	node := Blake2b256(leafPrefix, p.Leaf)
	for _, l := range p.Levels {
		if l.Right {
			node = hashNode(l.Sibling, node[:])
		} else {
			node = hashNode(node[:], l.Sibling)
		}
	}
	return node == root
}

type merkleProofJSON struct {
	LeafData string   `json:"leafData"`
	Levels   [][2]any `json:"levels"`
}

// MarshalJSON writes the form used by the REST API. The reference node has no
// binary form for these proofs.
func (p MerkleProof) MarshalJSON() ([]byte, error) {
	out := merkleProofJSON{LeafData: hex.EncodeToString(p.Leaf), Levels: [][2]any{}}
	for _, l := range p.Levels {
		side := 0
		if l.Right {
			side = 1
		}
		out.Levels = append(out.Levels, [2]any{hex.EncodeToString(l.Sibling), side})
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads the form written by MarshalJSON.
func (p *MerkleProof) UnmarshalJSON(data []byte) error {
	var in struct {
		LeafData string               `json:"leafData"`
		Levels   [][2]json.RawMessage `json:"levels"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("%w: %w", ErrMerkleProof, err)
	}
	leaf, err := hex.DecodeString(in.LeafData)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMerkleProof, err)
	}
	out := MerkleProof{Leaf: leaf}
	for _, l := range in.Levels {
		var digest string
		var side int
		if err := errors.Join(json.Unmarshal(l[0], &digest), json.Unmarshal(l[1], &side)); err != nil {
			return fmt.Errorf("%w: %w", ErrMerkleProof, err)
		}
		hash, err := hex.DecodeString(digest)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrMerkleProof, err)
		}
		if (len(hash) != 0 && len(hash) != DigestSize) || side < 0 || side > 1 {
			return fmt.Errorf("%w: level with %d byte hash on side %d", ErrMerkleProof, len(hash), side)
		}
		out.Levels = append(out.Levels, MerkleLevel{Sibling: hash, Right: side == 1})
	}
	*p = out
	return nil
}

// BatchMerkleProof proves that several leaves are in a tree without repeating
// the nodes their paths share.
type BatchMerkleProof struct {
	Leaves   []BatchLeaf
	Siblings []BatchSibling
}

// BatchLeaf is a proven leaf.
type BatchLeaf struct {
	Index int32
	Hash  Digest
}

// BatchSibling is a node that cannot be computed from the proven leaves.
type BatchSibling struct {
	// Hash is all zeros where the tree has no node.
	Hash Digest
	// Right says that this node is a right child.
	Right bool
}

func (s BatchSibling) bytes() []byte {
	if s.Hash == (Digest{}) {
		return nil
	}
	return s.Hash[:]
}

// BatchProof proves that the leaves at the given indices are in the tree. The
// indices may repeat and be in any order. As in the reference node, there is no
// proof of no leaves.
func (t *MerkleTree) BatchProof(indices []int) (BatchMerkleProof, error) {
	current := slices.Clone(indices)
	slices.Sort(current)
	current = slices.Compact(current)
	if len(current) == 0 {
		return BatchMerkleProof{}, fmt.Errorf("%w: none requested", ErrMerkleIndex)
	}
	if first, last := current[0], current[len(current)-1]; first < 0 || last >= len(t.leaves) {
		return BatchMerkleProof{}, fmt.Errorf("%w: %d to %d of %d", ErrMerkleIndex, first, last, len(t.leaves))
	}
	var p BatchMerkleProof
	for _, i := range current {
		//nolint:gosec // a tree of 2^31 leaves does not fit in a block
		p.Leaves = append(p.Leaves, BatchLeaf{Index: int32(i), Hash: t.levels[0][i]})
	}
	for _, level := range t.levels[:len(t.levels)-1] {
		var parents []int
		for k := 0; k < len(current); k++ {
			i := current[k]
			parents = append(parents, i/2)
			if k+1 < len(current) && current[k+1] == i^1 {
				k++
				continue
			}
			s := BatchSibling{Right: i%2 == 0}
			copy(s.Hash[:], sibling(level, i))
			p.Siblings = append(p.Siblings, s)
		}
		current = parents
	}
	return p, nil
}

// Verify reports whether the proof leads to root and every leaf is at its index.
//
// Indices must ascend, each sibling must be on the side that its index implies,
// and the path must end at the root of the tree.
func (p BatchMerkleProof) Verify(root Digest) bool {
	level := slices.Clone(p.Leaves)
	for i := range level {
		if level[i].Index < 0 || (i > 0 && level[i].Index <= level[i-1].Index) {
			return false
		}
	}
	siblings := p.Siblings
	for len(level) > 0 {
		next := make([]BatchLeaf, 0, len(level))
		for i := 0; i < len(level); i++ {
			node := level[i]
			parent := BatchLeaf{Index: node.Index / 2}
			if i+1 < len(level) && level[i+1].Index/2 == parent.Index {
				i++
				parent.Hash = hashNode(node.Hash[:], level[i].Hash[:])
				next = append(next, parent)
				continue
			}
			if len(siblings) == 0 || siblings[0].Right != (node.Index%2 == 0) {
				return false
			}
			if sibling := siblings[0]; sibling.Right {
				parent.Hash = hashNode(node.Hash[:], sibling.bytes())
			} else {
				parent.Hash = hashNode(sibling.bytes(), node.Hash[:])
			}
			siblings = siblings[1:]
			next = append(next, parent)
		}
		if len(siblings) == 0 && len(next) == 1 {
			return next[0].Index == 0 && next[0].Hash == root
		}
		level = next
	}
	return false
}

const (
	batchLeafSize    = 4 + DigestSize
	batchSiblingSize = DigestSize + 1
)

// Encode returns the binary form of the proof.
func (p BatchMerkleProof) Encode() []byte {
	out := make([]byte, 0, 8+len(p.Leaves)*batchLeafSize+len(p.Siblings)*batchSiblingSize)
	out = binary.BigEndian.AppendUint32(out, uint32(len(p.Leaves)))   //nolint:gosec // fits in memory
	out = binary.BigEndian.AppendUint32(out, uint32(len(p.Siblings))) //nolint:gosec // fits in memory
	for _, l := range p.Leaves {
		out = binary.BigEndian.AppendUint32(out, uint32(l.Index)) //nolint:gosec // keeps the bits
		out = append(out, l.Hash[:]...)
	}
	for _, s := range p.Siblings {
		out = append(out, s.Hash[:]...)
		if s.Right {
			out = append(out, 1)
		} else {
			out = append(out, 0)
		}
	}
	return out
}

// DecodeBatchMerkleProof reads a proof that takes up all of data.
func DecodeBatchMerkleProof(data []byte) (BatchMerkleProof, error) {
	if len(data) < 8 {
		return BatchMerkleProof{}, fmt.Errorf("%w: %d bytes", ErrMerkleProof, len(data))
	}
	leaves := uint64(binary.BigEndian.Uint32(data))
	siblings := uint64(binary.BigEndian.Uint32(data[4:]))
	data = data[8:]
	if uint64(len(data)) != leaves*batchLeafSize+siblings*batchSiblingSize {
		return BatchMerkleProof{}, fmt.Errorf(
			"%w: %d bytes for %d leaves and %d siblings", ErrMerkleProof, len(data), leaves, siblings,
		)
	}
	p := BatchMerkleProof{Leaves: make([]BatchLeaf, leaves), Siblings: make([]BatchSibling, siblings)}
	for i := range p.Leaves {
		index := int32(binary.BigEndian.Uint32(data)) //nolint:gosec // negative values are refused below
		if index < 0 {
			return BatchMerkleProof{}, fmt.Errorf("%w: index %d", ErrMerkleProof, index)
		}
		p.Leaves[i] = BatchLeaf{Index: index, Hash: Digest(data[4:batchLeafSize])}
		data = data[batchLeafSize:]
	}
	for i := range p.Siblings {
		side := data[DigestSize]
		if side > 1 {
			return BatchMerkleProof{}, fmt.Errorf("%w: side %d", ErrMerkleProof, side)
		}
		p.Siblings[i] = BatchSibling{Hash: Digest(data[:DigestSize]), Right: side == 1}
		data = data[batchSiblingSize:]
	}
	return p, nil
}
