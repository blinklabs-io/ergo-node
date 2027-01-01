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

// Package avltree implements the authenticated AVL+ tree that commits to the state of
// the chain and that scripts can use. A prover changes a tree and proves the changes. A
// verifier that knows only a digest of the tree checks them.
//
// The construction is that of https://eprint.iacr.org/2016/994. Proofs are consensus
// data, so the package makes the same comparisons and rotations as the reference
// implementation, also where a proof describes a tree that is not balanced.
package avltree

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// DigestSize is the size of the digest of a tree: the label of its root, followed by its
// height.
const DigestSize = crypto.DigestSize + 1

// Config describes the entries of a tree.
type Config struct {
	KeyLength int32
	// ValueLength belongs to FixedValueLength.
	ValueLength      int32
	FixedValueLength bool
}

func (c Config) checkKey(key []byte) error {
	if int64(len(key)) != int64(c.KeyLength) {
		return fmt.Errorf("key of %d bytes instead of %d", len(key), c.KeyLength)
	}
	// These are the keys of the ends of the tree.
	lowest, highest := true, true
	for _, b := range key {
		lowest = lowest && b == 0
		highest = highest && b == math.MaxUint8
	}
	if lowest || highest {
		return errors.New("key is reserved")
	}
	return nil
}

func (c Config) checkValue(value []byte) error {
	if c.FixedValueLength && int64(len(value)) != int64(c.ValueLength) {
		return fmt.Errorf("value of %d bytes instead of %d", len(value), c.ValueLength)
	}
	return nil
}

// OperationKind says what an operation does.
type OperationKind uint8

// The kinds of operations.
const (
	Lookup OperationKind = iota
	// Insert fails if the key exists.
	Insert
	// Update fails if the key does not exist.
	Update
	InsertOrUpdate
	// Remove fails if the key does not exist.
	Remove
	RemoveIfExists
	// Add adds Delta to the number in the first 8 bytes of a value. A key that does not exist has the value
	// zero, and one that gets it is removed. It fails if the value becomes negative.
	Add
)

// Operation reads or changes one key.
type Operation struct {
	Kind OperationKind
	Key  []byte
	// Value belongs to Insert, Update and InsertOrUpdate.
	Value []byte
	// Delta belongs to Add.
	Delta int64
}

func (o *Operation) onlyReads() bool { return o.Kind == Lookup }

// apply returns the new value of the key. Both values are nil if there is none.
func (o *Operation) apply(old *[]byte) (*[]byte, error) {
	switch o.Kind {
	case Lookup:
		return old, nil
	case Insert:
		if old != nil {
			return nil, errors.New("key exists")
		}
		return &o.Value, nil
	case Update:
		if old == nil {
			return nil, errors.New("key does not exist")
		}
		return &o.Value, nil
	case InsertOrUpdate:
		return &o.Value, nil
	case Remove:
		if old == nil {
			return nil, errors.New("key does not exist")
		}
		return nil, nil
	case RemoveIfExists:
		return nil, nil
	case Add:
		return add(old, o.Delta)
	default:
		return nil, fmt.Errorf("unknown operation %d", o.Kind)
	}
}

func add(old *[]byte, delta int64) (*[]byte, error) {
	if delta == 0 {
		return old, nil
	}
	var sum int64
	if old != nil {
		// Bytes after the number are ignored, and lost.
		if len(*old) < 8 {
			return nil, fmt.Errorf("number of %d bytes", len(*old))
		}
		sum = int64(binary.BigEndian.Uint64(*old)) //nolint:gosec // signed
		if delta > 0 && sum > math.MaxInt64-delta {
			return nil, errors.New("sum is too large")
		}
	}
	if sum < 0 && delta < math.MinInt64-sum {
		return nil, errors.New("sum is too small")
	}
	sum += delta
	if sum < 0 {
		return nil, errors.New("sum is negative")
	}
	if sum == 0 {
		return nil, nil
	}
	value := binary.BigEndian.AppendUint64(nil, uint64(sum))
	return &value, nil
}

type nodeKind uint8

const (
	leafNode nodeKind = iota
	internalNode
	// labelNode stands for a part of the tree that a proof leaves out, or that a prover
	// has not loaded.
	labelNode
)

// node is a node of the tree. Leaves form a list by their keys.
type node struct {
	kind    nodeKind
	balance int8
	// shared is set on nodes that the last proof covers. A change replaces them.
	shared bool
	// visited is set on nodes that the next proof has to show.
	visited bool
	labeled bool
	label   crypto.Digest

	// key is the lowest key to the right of an internal node. Verifiers do not know it.
	key         []byte
	next, value []byte
	left, right *node

	// nodes has the rest of a labelNode, unless it belongs to a verifier.
	nodes Nodes
}

const (
	leafPrefix     = 0
	internalPrefix = 1
)

// hash returns the label of the node.
func (n *node) hash() crypto.Digest {
	if n.labeled {
		return n.label
	}
	if n.kind == leafNode {
		n.label = crypto.Blake2b256([]byte{leafPrefix}, n.key, n.value, n.next)
	} else {
		left, right := n.left.hash(), n.right.hash()
		n.label = crypto.Blake2b256([]byte{internalPrefix, byte(n.balance)}, left[:], right[:]) //nolint:gosec // its bits
	}
	n.labeled = true
	return n.label
}

// change returns the node to use for a changed one: itself, or a copy if it is shared.
func (n *node) change() *node {
	if n.shared {
		c := *n
		c.shared, c.visited = false, false
		n = &c
	}
	n.labeled = false
	return n
}

func (n *node) with(left, right *node, balance int8) *node {
	c := n.change()
	c.left, c.right, c.balance = left, right, balance
	return c
}

// guide leads an operation down the tree. A prover compares keys and records where it
// goes. A verifier follows the record.
type guide interface {
	// goLeft reports whether the key is to the left below an internal node.
	goLeft(key []byte, n *node) (bool, error)
	// matches reports whether the key is that of the leaf that was reached.
	matches(key []byte, leaf *node) (bool, error)
	// replay repeats the comparisons with the keys of internal nodes, one for each call.
	replay() (int, error)
}

type tree struct {
	Config
	guide  guide
	root   *node
	height int
}

var (
	errOmitted = errors.New("proof leaves out a node that the operation needs")
	errShape   = errors.New("proof has another kind of node than the operation needs")
)

func asInternal(n *node) (*node, error) {
	if err := n.load(); err != nil {
		return nil, err
	}
	if n.kind != internalNode {
		return nil, errShape
	}
	return n, nil
}

func (t *tree) digest() [DigestSize]byte {
	label := t.root.hash()
	var d [DigestSize]byte
	copy(d[:], label[:])
	d[DigestSize-1] = byte(t.height) //nolint:gosec // callers check it
	return d
}

// perform runs an operation and returns the value before it, or nil if there was none.
func (t *tree) perform(op *Operation) (*[]byte, error) {
	if err := t.checkKey(op.Key); err != nil {
		return nil, err
	}
	r, err := t.modify(t.root, op)
	if err != nil {
		return nil, err
	}
	if !r.remove {
		t.root = r.node
		if r.grew {
			t.height++
		}
		return r.old, nil
	}
	root, err := asInternal(r.node)
	if err != nil {
		return nil, err
	}
	var d deletion
	newRoot, shrank, err := t.remove(&d, root, false)
	if err != nil {
		return nil, err
	}
	t.root = newRoot
	if shrank {
		t.height--
	}
	return r.old, nil
}

// modified is the result of an operation on a part of the tree.
type modified struct {
	node          *node
	changed, grew bool
	// remove is set if the leaf is still to be removed.
	remove bool
	old    *[]byte
}

func (t *tree) modify(n *node, op *Operation) (modified, error) {
	if err := n.load(); err != nil {
		return modified{}, err
	}
	switch n.kind {
	case leafNode:
		return t.modifyLeaf(n, op)
	case labelNode:
		return modified{}, errOmitted
	case internalNode:
	}
	left, err := t.guide.goLeft(op.Key, n)
	if err != nil {
		return modified{}, err
	}
	child := n.right
	if left {
		child = n.left
	}
	r, err := t.modify(child, op)
	if err != nil {
		return modified{}, err
	}
	// Nodes are only marked once the operation cannot fail in a prover.
	n.visited = true
	if !r.changed {
		return modified{node: n, remove: r.remove, old: r.old}, nil
	}
	out := modified{changed: true, old: r.old}
	switch {
	case left && r.grew && n.balance < 0:
		out.node, err = rotateRightAfterInsert(n, r.node)
	case !left && r.grew && n.balance > 0:
		out.node, err = rotateLeftAfterInsert(n, r.node)
	case left:
		balance := n.balance
		if r.grew {
			out.grew = balance == 0
			balance--
		}
		out.node = n.with(r.node, n.right, balance)
	default:
		balance := n.balance
		if r.grew {
			out.grew = balance == 0
			balance++
		}
		out.node = n.with(n.left, r.node, balance)
	}
	return out, err
}

func (t *tree) modifyLeaf(n *node, op *Operation) (modified, error) {
	found, err := t.guide.matches(op.Key, n)
	if err != nil {
		return modified{}, err
	}
	var old *[]byte
	if found {
		value := n.value
		old = &value
	}
	if op.onlyReads() {
		n.visited = true
		return modified{node: n, old: old}, nil
	}
	value, err := op.apply(old)
	if err != nil {
		return modified{}, err
	}
	if value == nil {
		n.visited = true
		return modified{node: n, remove: found, old: old}, nil
	}
	if err := t.checkValue(*value); err != nil {
		return modified{}, err
	}
	if found {
		c := n.change()
		n.visited = true
		c.value = *value
		return modified{node: c, changed: true, old: old}, nil
	}
	n.visited = true
	right := &node{kind: leafNode, key: op.Key, value: *value, next: n.next}
	left := n.change()
	left.next = op.Key
	return modified{
		node:    &node{kind: internalNode, key: op.Key, left: left, right: right},
		changed: true,
		grew:    true,
	}, nil
}

func rotateRightAfterInsert(n, left *node) (*node, error) {
	left, err := asInternal(left)
	if err != nil {
		return nil, err
	}
	if left.balance < 0 {
		right := n.with(left.right, n.right, 0)
		return left.with(left.left, right, 0), nil
	}
	return doubleRotateRight(n, left, n.right)
}

func rotateLeftAfterInsert(n, right *node) (*node, error) {
	right, err := asInternal(right)
	if err != nil {
		return nil, err
	}
	if right.balance > 0 {
		left := n.with(n.left, right.left, 0)
		return right.with(left, right.right, 0), nil
	}
	return doubleRotateLeft(n, n.left, right)
}

// doubleRotateLeft makes the left child of right the new root.
func doubleRotateLeft(n, left, right *node) (*node, error) {
	root, err := asInternal(right.left)
	if err != nil {
		return nil, err
	}
	leftBalance, rightBalance, err := balancesAfterDouble(root.balance)
	if err != nil {
		return nil, err
	}
	newLeft := n.with(left, root.left, leftBalance)
	newRight := right.with(root.right, right.right, rightBalance)
	return root.with(newLeft, newRight, 0), nil
}

// doubleRotateRight makes the right child of left the new root.
func doubleRotateRight(n, left, right *node) (*node, error) {
	root, err := asInternal(left.right)
	if err != nil {
		return nil, err
	}
	leftBalance, rightBalance, err := balancesAfterDouble(root.balance)
	if err != nil {
		return nil, err
	}
	newRight := n.with(root.right, right, rightBalance)
	newLeft := left.with(left.left, root.left, leftBalance)
	return root.with(newLeft, newRight, 0), nil
}

func balancesAfterDouble(root int8) (left, right int8, err error) {
	switch root {
	case 0:
		return 0, 0, nil
	case -1:
		return 0, 1, nil
	case 1:
		return -1, 0, nil
	default:
		// Only a proof can have such a node.
		return 0, 0, fmt.Errorf("node with balance %d", root)
	}
}

// deletion holds the leaf that moves to the place of the removed one.
type deletion struct{ moved *node }

// remove deletes a leaf below n and the internal node with its key. It reports whether
// the subtree got lower. With highest set it deletes the last leaf of the subtree and
// keeps it in d. Otherwise the guide leads to the leaf.
func (t *tree) remove(d *deletion, n *node, highest bool) (*node, bool, error) {
	n.visited = true
	direction := 1
	if !highest {
		var err error
		if direction, err = t.guide.replay(); err != nil {
			return nil, false, err
		}
	}
	// Only the children that the cases below look at are needed.
	if direction >= 0 {
		if err := n.right.load(); err != nil {
			return nil, false, err
		}
	}
	if direction <= 0 {
		if err := n.left.load(); err != nil {
			return nil, false, err
		}
	}
	switch {
	case direction < 0 && n.left.kind == leafNode:
		return nil, false, errShape
	case direction >= 0 && n.right.kind == leafNode:
		leaf := n.right
		leaf.visited = true
		if highest {
			d.moved = leaf
			return n.left, true, nil
		}
		if direction != 0 {
			return nil, false, errShape
		}
		left, err := changeLastLeaf(n.left, leaf.next)
		return left, true, err
	case direction == 0 && n.left.kind == leafNode:
		leaf := n.left
		leaf.visited = true
		right, err := changeFirstLeaf(n.right, leaf.key, leaf.value)
		return right, true, err
	case direction <= 0:
		return t.removeLeft(d, n, direction == 0)
	default:
		return t.removeRight(d, n, highest)
	}
}

// removeLeft deletes a leaf to the left of n. If found is set, n has the key to remove.
// The last leaf on the left then replaces the first one on the right, which has it too.
func (t *tree) removeLeft(d *deletion, n *node, found bool) (*node, bool, error) {
	child, err := asInternal(n.left)
	if err != nil {
		return nil, false, err
	}
	left, shrank, err := t.remove(d, child, found)
	if err != nil {
		return nil, false, err
	}
	if found {
		moved := d.moved
		right, err := changeFirstLeaf(n.right, moved.key, moved.value)
		if err != nil {
			return nil, false, err
		}
		n = n.with(n.left, right, n.balance)
		n.key = moved.key
	}
	if !shrank || n.balance <= 0 {
		balance := n.balance
		if shrank {
			balance++
		}
		return n.with(left, n.right, balance), shrank && balance == 0, nil
	}
	n.right.visited = true
	right, err := asInternal(n.right)
	if err != nil {
		return nil, false, err
	}
	if right.balance < 0 {
		right.left.visited = true
		root, err := doubleRotateLeft(n, left, right)
		return root, true, err
	}
	balance := right.balance
	newLeft := n.with(left, right.left, 1-balance)
	root := right.with(newLeft, right.right, balance-1)
	return root, root.balance == 0, nil
}

func (t *tree) removeRight(d *deletion, n *node, highest bool) (*node, bool, error) {
	child, err := asInternal(n.right)
	if err != nil {
		return nil, false, err
	}
	right, shrank, err := t.remove(d, child, highest)
	if err != nil {
		return nil, false, err
	}
	if !shrank || n.balance >= 0 {
		balance := n.balance
		if shrank {
			balance--
		}
		return n.with(n.left, right, balance), shrank && balance == 0, nil
	}
	n.left.visited = true
	left, err := asInternal(n.left)
	if err != nil {
		return nil, false, err
	}
	if left.balance > 0 {
		left.right.visited = true
		root, err := doubleRotateRight(n, left, right)
		return root, true, err
	}
	balance := left.balance
	newRight := n.with(left.right, right, -balance-1)
	root := left.with(left.left, newRight, 1+balance)
	return root, root.balance == 0, nil
}

func changeLastLeaf(n *node, next []byte) (*node, error) {
	if err := n.load(); err != nil {
		return nil, err
	}
	n.visited = true
	switch n.kind {
	case leafNode:
		c := n.change()
		c.next = next
		return c, nil
	case internalNode:
		right, err := changeLastLeaf(n.right, next)
		if err != nil {
			return nil, err
		}
		return n.with(n.left, right, n.balance), nil
	case labelNode:
	}
	return nil, errOmitted
}

func changeFirstLeaf(n *node, key, value []byte) (*node, error) {
	if err := n.load(); err != nil {
		return nil, err
	}
	n.visited = true
	switch n.kind {
	case leafNode:
		c := n.change()
		c.key, c.value = key, value
		return c, nil
	case internalNode:
		left, err := changeFirstLeaf(n.left, key, value)
		if err != nil {
			return nil, err
		}
		return n.with(left, n.right, n.balance), nil
	case labelNode:
	}
	return nil, errOmitted
}

// result copies a value for a caller.
func result(v *[]byte) ([]byte, bool) {
	if v == nil {
		return nil, false
	}
	return bytes.Clone(*v), true
}

// clone copies an operation, whose key and value the tree keeps.
func (o *Operation) clone() *Operation {
	c := *o
	c.Key, c.Value = bytes.Clone(o.Key), bytes.Clone(o.Value)
	return &c
}
