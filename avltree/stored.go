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

	"github.com/blinklabs-io/ergo-node/crypto"
)

// Nodes reads the stored nodes of a tree by their labels.
type Nodes interface {
	Node(label crypto.Digest) ([]byte, error)
}

// StoredNode is a node in the format that the reference node stores and sends. Its
// children are in it by their labels.
type StoredNode struct {
	Label crypto.Digest
	Data  []byte
}

// ErrStored reports a stored node that is missing or malformed. A prover cannot be used
// after it.
var ErrStored = errors.New("cannot load a node of the tree")

// StoredKeyLength is the length of the keys of a stored tree.
const StoredKeyLength = 32

const (
	storedInternal = 0
	storedLeaf     = 1
)

// stored returns a node that is loaded when it is needed.
func stored(nodes Nodes, label crypto.Digest) *node {
	return &node{kind: labelNode, labeled: true, label: label, shared: true, nodes: nodes}
}

// load completes a node in place, so that every tree with the node has it.
func (n *node) load() error {
	if n.kind != labelNode || n.nodes == nil {
		return nil
	}
	data, err := n.nodes.Node(n.label)
	if err != nil {
		return fmt.Errorf("%w: %x: %w", ErrStored, n.label, err)
	}
	loaded, err := decodeNode(data, n.nodes)
	if err != nil {
		return fmt.Errorf("%w: %x: %w", ErrStored, n.label, err)
	}
	if loaded.hash() != n.label {
		return fmt.Errorf("%w: %x has the data of %x", ErrStored, n.label, loaded.hash())
	}
	loaded.shared, loaded.visited = true, n.visited
	*n = *loaded
	return nil
}

func decodeNode(data []byte, nodes Nodes) (*node, error) {
	const keys = StoredKeyLength
	switch {
	case len(data) == 2+keys+2*crypto.DigestSize && data[0] == storedInternal:
		children := data[2+keys:]
		return &node{
			kind:    internalNode,
			balance: int8(data[1]), //nolint:gosec // its bits
			key:     data[2 : 2+keys],
			left:    stored(nodes, crypto.Digest(children[:crypto.DigestSize])),
			right:   stored(nodes, crypto.Digest(children[crypto.DigestSize:])),
		}, nil
	case len(data) >= 1+keys+4+keys && data[0] == storedLeaf:
		key, rest := data[1:1+keys], data[1+keys:]
		value := rest[4 : len(rest)-keys]
		if int64(binary.BigEndian.Uint32(rest)) != int64(len(value)) {
			break
		}
		return &node{kind: leafNode, key: key, value: value, next: rest[len(rest)-keys:]}, nil
	}
	return nil, fmt.Errorf("malformed node of %d bytes", len(data))
}

func (n *node) encode() StoredNode {
	var data []byte
	if n.kind == internalNode {
		left, right := n.left.hash(), n.right.hash()
		data = append(data, storedInternal, byte(n.balance)) //nolint:gosec // its bits
		data = append(append(append(data, n.key...), left[:]...), right[:]...)
	} else {
		data = append(append(data, storedLeaf), n.key...)
		data = binary.BigEndian.AppendUint32(data, uint32(len(n.value))) //nolint:gosec // far below 4 GiB
		data = append(append(data, n.value...), n.next...)
	}
	return StoredNode{Label: n.hash(), Data: data}
}

// OpenProver continues with a stored tree, whose nodes it loads when it needs them.
func OpenProver(c Config, digest [DigestSize]byte, nodes Nodes) (*Prover, error) {
	p, err := NewProver(c)
	if err != nil {
		return nil, err
	}
	if c.KeyLength != StoredKeyLength {
		return nil, fmt.Errorf("stored tree with keys of %d bytes", c.KeyLength)
	}
	root := stored(nodes, crypto.Digest(digest[:crypto.DigestSize]))
	p.proven, p.tree.root, p.tree.height = root, root, int(digest[crypto.DigestSize])
	return p, nil
}

// Changes returns the nodes that the operations since the last proof added to the tree
// and removed from it. Call it before Proof.
func (p *Prover) Changes() (added, removed []StoredNode) {
	kept := map[*node]bool{}
	labels := map[crypto.Digest]int{}
	var add func(n *node)
	add = func(n *node) {
		if n.shared {
			kept[n] = true
			return
		}
		labels[n.hash()] = len(added)
		added = append(added, n.encode())
		if n.kind == internalNode {
			add(n.left)
			add(n.right)
		}
	}
	add(p.tree.root)
	same := map[int]bool{}
	var remove func(n *node)
	remove = func(n *node) {
		// A node that was never loaded is still in the tree.
		if kept[n] || n.kind == labelNode {
			return
		}
		if i, ok := labels[n.hash()]; ok {
			same[i] = true
		} else {
			removed = append(removed, n.encode())
		}
		if n.kind == internalNode {
			remove(n.left)
			remove(n.right)
		}
	}
	remove(p.proven)
	if len(same) > 0 {
		// Operations can restore a node.
		rest := added[:0]
		for i, n := range added {
			if !same[i] {
				rest = append(rest, n)
			}
		}
		added = rest
	}
	return added, removed
}

// Prune drops all but the upper levels of the tree from memory. The nodes must be stored,
// and no operation may have run since the last proof.
func (p *Prover) Prune(levels int, nodes Nodes) { prune(p.tree.root, levels, nodes) }

func prune(n *node, levels int, nodes Nodes) {
	switch {
	case n.kind == labelNode:
		n.nodes = nodes
	case levels <= 0:
		*n = *stored(nodes, n.hash())
	case n.kind == internalNode:
		prune(n.left, levels-1, nodes)
		prune(n.right, levels-1, nodes)
	}
}

// Find reads the value of a key from a stored tree.
func Find(nodes Nodes, digest [DigestSize]byte, key []byte) (value []byte, found bool, err error) {
	n := stored(nodes, crypto.Digest(digest[:crypto.DigestSize]))
	for {
		if err := n.load(); err != nil {
			return nil, false, err
		}
		switch {
		case n.kind == leafNode:
			return n.value, bytes.Equal(n.key, key), nil
		case bytes.Compare(key, n.key) < 0:
			n = n.left
		default:
			n = n.right
		}
	}
}
