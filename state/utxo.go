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

// Package state keeps the set of unspent boxes in an authenticated tree, applies blocks to
// it and undoes them.
package state

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/blinklabs-io/ergo-node/avltree"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/storage"
)

var (
	// ErrNotFound reports a box that is not in the state.
	ErrNotFound = errors.New("box is not in the state")
	// ErrParent reports a block that does not follow the one that was applied last.
	ErrParent = errors.New("block does not follow the state")
	// ErrProofs reports a block whose header commits to other AD proofs.
	ErrProofs = errors.New("header has the root of other AD proofs")
	// ErrVersion reports a version that the state cannot return to.
	ErrVersion = errors.New("version is not kept")
)

// DefaultKeepVersions is how many blocks the reference node can undo by default.
const DefaultKeepVersions = 200

// cachedLevels is how many levels of the tree stay in memory between blocks. With all
// their nodes these take about 10 MB.
const cachedLevels = 15

// Digest is the root and the height of the tree, as headers have it.
type Digest = [avltree.DigestSize]byte

// Version is the state after a block. Before the first one, ID is zero.
type Version struct {
	ID     crypto.Digest
	Height int32
	Digest Digest
}

// Options configures the state.
type Options struct {
	Network *params.Network
	// KeepVersions is how many blocks can be undone.
	KeepVersions uint32
}

// UTXO is the set of unspent boxes. Its methods are safe for concurrent use.
type UTXO struct {
	db   storage.DB
	keep uint32

	// writing is held while blocks are applied or undone.
	writing sync.Mutex
	prover  *avltree.Prover
	nodes   *nodes

	mu      sync.RWMutex
	version Version
}

// nodes reads the tree from a snapshot.
type nodes struct{ snapshot storage.Snapshot }

func (n *nodes) Node(label crypto.Digest) ([]byte, error) {
	if n.snapshot == nil {
		return nil, errors.New("no snapshot")
	}
	return n.snapshot.Get(storage.StateNodeKey(label))
}

func treeConfig() avltree.Config { return avltree.Config{KeyLength: crypto.DigestSize} }

// Open continues with the state in db, or creates the one before the first block.
func Open(db storage.DB, o Options) (*UTXO, error) {
	u := &UTXO{db: db, keep: o.KeepVersions, nodes: &nodes{}}
	snapshot, err := db.Snapshot()
	if err != nil {
		return nil, err
	}
	defer snapshot.Close()
	u.version, err = readVersion(snapshot)
	if errors.Is(err, storage.ErrNotFound) {
		return u, u.create(o.Network)
	}
	if err != nil {
		return nil, err
	}
	if err := u.forget(snapshot); err != nil {
		return nil, err
	}
	return u, u.reset()
}

// create stores the boxes that exist before the first block.
func (u *UTXO) create(network *params.Network) error {
	boxes, err := ledger.GenesisBoxes(network)
	if err != nil {
		return err
	}
	prover, err := avltree.NewProver(treeConfig())
	if err != nil {
		return err
	}
	if err := perform(prover, ledger.NewBoxChanges(boxes)); err != nil {
		return err
	}
	added, _ := prover.Changes()
	version := Version{Digest: prover.Digest()}
	if version.Digest != network.GenesisStateDigest {
		return fmt.Errorf("genesis state %x instead of %x", version.Digest, network.GenesisStateDigest)
	}
	batch := u.db.NewBatch()
	for _, n := range added {
		batch.Put(storage.StateNodeKey(n.Label), n.Data)
	}
	writeVersion(batch, version)
	if err := batch.Commit(); err != nil {
		return err
	}
	u.version = version
	return u.reset()
}

// forget removes what undoes blocks that no longer have to be undone, after KeepVersions
// became lower.
func (u *UTXO) forget(snapshot storage.Snapshot) error {
	batch := u.db.NewBatch()
	oldest := storage.StateUndo(u.oldestUndo(u.version.Height))
	for e, err := range snapshot.Scan(storage.Range{Prefix: storage.StateUndoPrefix()}) {
		if err != nil {
			return err
		}
		if string(e.Key) >= string(oldest) {
			break
		}
		batch.Delete(append([]byte(nil), e.Key...))
	}
	return batch.Commit()
}

// oldestUndo returns the lowest block that can be undone if height is the last one.
func (u *UTXO) oldestUndo(height int32) uint32 {
	return uint32(max(0, int64(height)-int64(u.keep)) + 1) //nolint:gosec // at most height + 1
}

// reset drops the tree from memory.
func (u *UTXO) reset() error {
	var err error
	u.prover, err = avltree.OpenProver(treeConfig(), u.version.Digest, u.nodes)
	return err
}

// Version returns the last block and the digest of the state after it.
func (u *UTXO) Version() Version {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.version
}

func (u *UTXO) setVersion(v Version) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.version = v
}

// perform makes the changes in the order that AD proofs need.
func perform(p *avltree.Prover, c *ledger.BoxChanges) error {
	run := func(op avltree.Operation) error {
		_, _, err := p.Perform(op)
		if err != nil && !errors.Is(err, avltree.ErrStored) {
			err = &consensus.RuleError{
				Rule: consensus.RuleStateOperation, Err: fmt.Errorf("box %x: %w", op.Key, err),
			}
		}
		return err
	}
	for _, id := range c.Read {
		if err := run(avltree.Operation{Kind: avltree.Lookup, Key: id[:]}); err != nil {
			return err
		}
	}
	for _, id := range c.Spent {
		if err := run(avltree.Operation{Kind: avltree.Remove, Key: id[:]}); err != nil {
			return err
		}
	}
	for _, b := range c.Created {
		if err := run(avltree.Operation{Kind: avltree.Insert, Key: b.ID[:], Value: b.Bytes}); err != nil {
			return err
		}
	}
	return nil
}

// Apply makes the changes of the next block and returns its AD proofs. The caller has
// validated the block, except that the changes lead to the digest in its header. Writes
// that also adds to the batch take effect with the changes. If Apply fails, the state
// stays as it was.
func (u *UTXO) Apply(h *sigma.Header, c *ledger.BoxChanges, also func(storage.Batch)) (proofs []byte, err error) {
	u.writing.Lock()
	defer u.writing.Unlock()
	before := u.version
	if h.ParentID != before.ID || int64(h.Height) != int64(before.Height)+1 {
		return nil, fmt.Errorf("%w: block %x at %d after %x at %d", ErrParent, h.ID, h.Height, before.ID, before.Height)
	}
	snapshot, err := u.db.Snapshot()
	if err != nil {
		return nil, err
	}
	u.nodes.snapshot = snapshot
	defer func() {
		u.nodes.snapshot = nil
		snapshot.Close()
		if err != nil {
			err = errors.Join(err, u.reset())
		}
	}()

	if err := perform(u.prover, c); err != nil {
		return nil, err
	}
	after := Version{ID: h.ID, Height: h.Height, Digest: u.prover.Digest()}
	if after.Digest != h.StateRoot {
		return nil, &consensus.RuleError{
			Rule: consensus.RuleStateDigest,
			Err:  fmt.Errorf("state %x instead of %x", after.Digest, h.StateRoot),
		}
	}
	added, removed := u.prover.Changes()
	proofs = u.prover.Proof()
	if root := crypto.Blake2b256(proofs); root != h.ADProofsRoot {
		return nil, fmt.Errorf("%w: %x instead of %x", ErrProofs, root, h.ADProofsRoot)
	}

	batch := u.db.NewBatch()
	for _, n := range removed {
		batch.Delete(storage.StateNodeKey(n.Label))
	}
	for _, n := range added {
		batch.Put(storage.StateNodeKey(n.Label), n.Data)
	}
	if u.keep > 0 {
		storage.PutParts(batch, storage.StateUndo(uint32(h.Height)), encodeUndo(before, added, removed)) //nolint:gosec // positive
		if last := u.oldestUndo(h.Height) - 1; last > 0 {
			if err := storage.DeleteAll(snapshot, batch, storage.StateUndo(last)); err != nil {
				return nil, err
			}
		}
	}
	writeVersion(batch, after)
	if also != nil {
		also(batch)
	}
	if err := batch.Commit(); err != nil {
		return nil, err
	}
	u.prover.Prune(cachedLevels, u.nodes)
	u.setVersion(after)
	return proofs, nil
}

// Prove returns what Apply would: the digest after the changes and the AD proofs. It
// leaves the state as it is.
func (u *UTXO) Prove(c *ledger.BoxChanges) (Digest, []byte, error) {
	v, err := u.View()
	if err != nil {
		return Digest{}, nil, err
	}
	defer v.Close()
	return v.Prove(c)
}

// Rollback undoes blocks until the one with the identifier is the last. Zero is the state
// before the first block. Writes that also adds to the batch take effect together with
// it. If Rollback fails, the state stays as it was.
func (u *UTXO) Rollback(id crypto.Digest, also func(storage.Batch)) error {
	u.writing.Lock()
	defer u.writing.Unlock()
	version := u.version
	if version.ID == id {
		return nil
	}
	snapshot, err := u.db.Snapshot()
	if err != nil {
		return err
	}
	defer snapshot.Close()
	batch := u.db.NewBatch()
	for version.ID != id {
		if version.Height <= 0 {
			return fmt.Errorf("%w: %x", ErrVersion, id)
		}
		key := storage.StateUndo(uint32(version.Height)) //nolint:gosec // positive
		data, err := storage.GetParts(snapshot, key)
		if errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("%w: %x", ErrVersion, id)
		}
		if err != nil {
			return err
		}
		before, err := undo(batch, data)
		if err != nil {
			return fmt.Errorf("block at %d: %w", version.Height, err)
		}
		if err := storage.DeleteAll(snapshot, batch, key); err != nil {
			return err
		}
		version = before
	}
	writeVersion(batch, version)
	if also != nil {
		also(batch)
	}
	if err := batch.Commit(); err != nil {
		return err
	}
	u.setVersion(version)
	return u.reset()
}

// View is the state after one block. Later blocks do not change it.
type View struct {
	nodes   nodes
	version Version
}

// View returns the current state. The caller closes it.
func (u *UTXO) View() (*View, error) {
	snapshot, err := u.db.Snapshot()
	if err != nil {
		return nil, err
	}
	version, err := readVersion(snapshot)
	if err != nil {
		snapshot.Close()
		return nil, err
	}
	return &View{nodes: nodes{snapshot}, version: version}, nil
}

// Close releases the view.
func (v *View) Close() { v.nodes.snapshot.Close() }

// Version returns the last block of the view.
func (v *View) Version() Version { return v.version }

// Box returns the bytes of an unspent box, or ErrNotFound.
func (v *View) Box(id crypto.Digest) ([]byte, error) {
	data, found, err := avltree.Find(&v.nodes, v.version.Digest, id[:])
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: %x", ErrNotFound, id)
	}
	return data, nil
}

// Prove returns the digest after the changes and the AD proofs for them.
func (v *View) Prove(c *ledger.BoxChanges) (Digest, []byte, error) {
	prover, err := avltree.OpenProver(treeConfig(), v.version.Digest, &v.nodes)
	if err != nil {
		return Digest{}, nil, err
	}
	if err := perform(prover, c); err != nil {
		return Digest{}, nil, err
	}
	return prover.Digest(), prover.Proof(), nil
}

// versionName is the name of the version in the metadata.
const versionName = "utxo"

func writeVersion(b storage.Batch, v Version) {
	b.Put(storage.StateMetaKey(versionName), encodeVersion(v))
}

func readVersion(s storage.Snapshot) (Version, error) {
	data, err := s.Get(storage.StateMetaKey(versionName))
	if err != nil {
		return Version{}, err
	}
	v, rest, err := decodeVersion(data)
	if err == nil && len(rest) > 0 {
		err = errMalformed
	}
	return v, err
}

func checkedLength(n int) uint32 {
	if n < 0 || n > math.MaxUint32 {
		panic("state: length does not fit in 32 bits")
	}
	return uint32(n)
}
