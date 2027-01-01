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

package state_test

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/blinklabs-io/ergo-node/avltree"
	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/state"
	"github.com/blinklabs-io/ergo-node/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func memory(t testing.TB) storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

func open(t testing.TB, db storage.DB, network *params.Network, keep uint32) *state.UTXO {
	t.Helper()
	u, err := state.Open(db, state.Options{Network: network, KeepVersions: keep})
	require.NoError(t, err)
	return u
}

// contents returns everything in the database.
func contents(t testing.TB, db storage.DB) map[string]string {
	t.Helper()
	s, err := db.Snapshot()
	require.NoError(t, err)
	defer s.Close()
	all := map[string]string{}
	for e, err := range s.Scan(storage.Range{}) {
		require.NoError(t, err)
		all[string(e.Key)] = string(e.Value)
	}
	return all
}

func requireRule(t testing.TB, want consensus.Rule, err error) {
	t.Helper()
	var violated *consensus.RuleError
	require.True(t, errors.As(err, &violated), "%v", err)
	require.Equal(t, want, violated.Rule)
}

func TestGenesis(t *testing.T) {
	t.Parallel()
	for _, network := range []*params.Network{params.Mainnet(), params.Testnet(), params.Devnet()} {
		t.Run(network.Name, func(t *testing.T) {
			t.Parallel()
			db := memory(t)
			u := open(t, db, network, state.DefaultKeepVersions)
			want := state.Version{Digest: network.GenesisStateDigest}
			require.Equal(t, want, u.Version())
			require.Equal(t, want, open(t, db, network, state.DefaultKeepVersions).Version())

			view, err := u.View()
			require.NoError(t, err)
			defer view.Close()
			boxes, err := ledger.GenesisBoxes(network)
			require.NoError(t, err)
			require.Len(t, boxes, 3)
			for _, b := range boxes {
				data, err := view.Box(b.ID)
				require.NoError(t, err)
				require.Equal(t, b.Bytes, data)
			}
			_, err = view.Box(crypto.Digest{1})
			require.ErrorIs(t, err, state.ErrNotFound)
		})
	}
	other := params.Mainnet()
	other.NoPremineProof[0] += " "
	_, err := state.Open(memory(t), state.Options{Network: other})
	require.ErrorContains(t, err, "genesis state")
}

type block struct {
	header  *sigma.Header
	changes *ledger.BoxChanges
}

func decodeBlock(t testing.TB, header, transactions string) block {
	t.Helper()
	h, err := ledger.ReadHeader(codec.NewReader(unhex(t, header)))
	require.NoError(t, err)
	txs, err := ledger.ReadBlockTransactions(codec.NewReader(unhex(t, transactions)))
	require.NoError(t, err)
	changes, err := txs.Changes()
	require.NoError(t, err)
	return block{h, changes}
}

// firstBlocks returns blocks that the reference node applied to the genesis state.
func firstBlocks(t testing.TB) []block {
	t.Helper()
	type response struct {
		Name   string `json:"name"`
		Blocks []struct {
			StateDigest  string `json:"stateDigest"`
			Header       string `json:"header"`
			Transactions string `json:"blockTransactions"`
		} `json:"blocks"`
	}
	responses, err := conformance.Responses[response]("blocks")
	require.NoError(t, err)
	at := slices.IndexFunc(responses, func(r response) bool { return r.Name == "mainnet-1-10" })
	require.GreaterOrEqual(t, at, 0)
	var blocks []block
	for _, b := range responses[at].Blocks {
		decoded := decodeBlock(t, b.Header, b.Transactions)
		require.Equal(t, b.StateDigest, hex.EncodeToString(decoded.header.StateRoot[:]))
		blocks = append(blocks, decoded)
	}
	require.Len(t, blocks, 10)
	return blocks
}

func TestMainnetBlocks(t *testing.T) {
	t.Parallel()
	blocks := firstBlocks(t)
	db := memory(t)
	u := open(t, db, params.Mainnet(), state.DefaultKeepVersions)
	before := []map[string]string{contents(t, db)}
	ids := []crypto.Digest{{}}
	for _, b := range blocks {
		digest, want, err := u.Prove(b.changes)
		require.NoError(t, err)
		require.Equal(t, b.header.StateRoot, digest)
		proofs, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
		require.Equal(t, want, proofs)
		require.Equal(t, state.Version{ID: b.header.ID, Height: b.header.Height, Digest: b.header.StateRoot}, u.Version())
		before = append(before, contents(t, db))
		ids = append(ids, b.header.ID)
	}
	for i := range blocks {
		require.NoError(t, u.Rollback(ids[i], nil))
		require.Equal(t, before[i], contents(t, db))
		for _, b := range blocks[i:] {
			_, err := u.Apply(b.header, b.changes, nil)
			require.NoError(t, err)
		}
		require.Equal(t, before[len(blocks)], contents(t, db))
	}
}

// The AD proofs of captured blocks cover the changes in the order that Changes has them.
func TestCorpusChanges(t *testing.T) {
	t.Parallel()
	blocks, err := conformance.Corpus()
	require.NoError(t, err)
	for _, b := range blocks {
		if len(b.Parents) == 0 {
			continue
		}
		t.Run(b.Entry.Name(), func(t *testing.T) {
			t.Parallel()
			decoded := decodeBlock(t, b.Header, b.BlockTransactions)
			parent, err := ledger.ReadHeader(codec.NewReader(unhex(t, b.Parents[0])))
			require.NoError(t, err)
			proofs, err := ledger.ReadADProofs(codec.NewReader(unhex(t, b.ADProofs)))
			require.NoError(t, err)
			v, err := avltree.NewVerifier(avltree.Config{KeyLength: 32}, parent.StateRoot[:], proofs.Proof, nil)
			require.NoError(t, err)
			for _, id := range decoded.changes.Read {
				_, _, err := v.Perform(avltree.Operation{Kind: avltree.Lookup, Key: id[:]})
				require.NoError(t, err)
			}
			for _, id := range decoded.changes.Spent {
				_, found, err := v.Perform(avltree.Operation{Kind: avltree.Remove, Key: id[:]})
				require.NoError(t, err)
				require.True(t, found)
			}
			for _, box := range decoded.changes.Created {
				_, _, err := v.Perform(avltree.Operation{Kind: avltree.Insert, Key: box.ID[:], Value: box.Bytes})
				require.NoError(t, err)
			}
			digest, err := v.Digest()
			require.NoError(t, err)
			require.Equal(t, decoded.header.StateRoot, digest)
		})
	}
}

// maker makes blocks with random changes. Their headers only have what the state uses.
type maker struct {
	random *rand.Rand
	next   uint64
	boxes  map[crypto.Digest][]byte
}

func newMaker(seed uint64) *maker {
	return &maker{random: rand.New(rand.NewPCG(seed, 0)), boxes: map[crypto.Digest][]byte{}} //nolint:gosec // repeatable
}

func (m *maker) block(t testing.TB, u *state.UTXO) block {
	t.Helper()
	c := m.changes()
	return block{child(t, u, c, m.random.Uint64()), c}
}

func (m *maker) changes() *ledger.BoxChanges {
	known := slices.SortedFunc(maps.Keys(m.boxes), func(a, b crypto.Digest) int {
		return slices.Compare(a[:], b[:])
	})
	c := &ledger.BoxChanges{}
	for range m.random.IntN(3) {
		c.Read = append(c.Read, crypto.Blake2b256([]byte{byte(m.random.IntN(9))})) //nolint:gosec // small
	}
	for _, id := range known {
		switch m.random.IntN(8) {
		case 0:
			c.Spent = append(c.Spent, id)
			delete(m.boxes, id)
		case 1:
			c.Read = append(c.Read, id)
		}
	}
	var created []*sigma.Box
	for range m.random.IntN(30) {
		m.next++
		data := binary.BigEndian.AppendUint64(nil, m.next)
		b := &sigma.Box{ID: crypto.Blake2b256(data), Bytes: data}
		created = append(created, b)
		m.boxes[b.ID] = data
	}
	c.Created = ledger.NewBoxChanges(created).Created
	return c
}

func child(t testing.TB, u *state.UTXO, c *ledger.BoxChanges, nonce uint64) *sigma.Header {
	t.Helper()
	digest, proofs, err := u.Prove(c)
	require.NoError(t, err)
	v := u.Version()
	return &sigma.Header{
		ID:       crypto.Blake2b256(binary.BigEndian.AppendUint64(v.ID[:], nonce)),
		ParentID: v.ID, Height: v.Height + 1,
		StateRoot: digest, ADProofsRoot: crypto.Blake2b256(proofs),
	}
}

func TestRandomChain(t *testing.T) {
	t.Parallel()
	for seed := range uint64(4) {
		const keep = 7
		db := memory(t)
		u := open(t, db, params.Devnet(), keep)
		m := newMaker(seed)
		type point struct {
			version  state.Version
			contents map[string]string
			boxes    map[crypto.Digest][]byte
		}
		points := []point{{u.Version(), contents(t, db), maps.Clone(m.boxes)}}
		kept := 0 // blocks that can be undone
		for range 80 {
			switch m.random.IntN(6) {
			case 0:
				u = open(t, db, params.Devnet(), keep)
			case 1:
				back := min(m.random.IntN(keep+3), len(points)-1)
				to := points[len(points)-1-back]
				before := contents(t, db)
				err := u.Rollback(to.version.ID, nil)
				if back > kept {
					require.ErrorIs(t, err, state.ErrVersion)
					require.True(t, maps.Equal(before, contents(t, db)))
					break
				}
				require.NoError(t, err)
				points = points[:len(points)-back]
				kept -= back
				m.boxes = maps.Clone(to.boxes)
				require.Equal(t, to.version, u.Version())
				requireSameTree(t, to.contents, contents(t, db))
			default:
				b := m.block(t, u)
				_, err := u.Apply(b.header, b.changes, nil)
				require.NoError(t, err)
				points = append(points, point{u.Version(), contents(t, db), maps.Clone(m.boxes)})
				kept = min(kept+1, keep)
			}
			view, err := u.View()
			require.NoError(t, err)
			for id, want := range m.boxes {
				got, err := view.Box(id)
				require.NoError(t, err)
				require.Equal(t, want, got)
			}
			view.Close()
		}
	}
}

// requireSameTree ignores what undoes blocks, because a rollback does not restore the
// parts of it that were already removed.
func requireSameTree(t testing.TB, want, got map[string]string) {
	t.Helper()
	isUndo := func(key, _ string) bool { return key[0] == storage.StateUndoPrefix()[0] }
	want, got = maps.Clone(want), maps.Clone(got)
	maps.DeleteFunc(want, isUndo)
	maps.DeleteFunc(got, isUndo)
	require.True(t, maps.Equal(want, got))
}

func TestRejectedBlocks(t *testing.T) {
	t.Parallel()
	db := memory(t)
	u := open(t, db, params.Devnet(), state.DefaultKeepVersions)
	m := newMaker(1)
	for range 5 {
		b := m.block(t, u)
		_, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
	}
	version, before := u.Version(), contents(t, db)
	good := m.block(t, u)
	require.NotEmpty(t, good.changes.Created)
	require.NotEmpty(t, good.changes.Spent)

	with := func(change func(h *sigma.Header, c *ledger.BoxChanges)) block {
		h, c := *good.header, *good.changes
		c.Spent, c.Created = slices.Clone(c.Spent), slices.Clone(c.Created)
		change(&h, &c)
		return block{&h, &c}
	}
	for name, test := range map[string]struct {
		block block
		rule  consensus.Rule
		err   error
	}{
		"parent": {block: with(func(h *sigma.Header, _ *ledger.BoxChanges) { h.ParentID[0]++ }), err: state.ErrParent},
		"height": {block: with(func(h *sigma.Header, _ *ledger.BoxChanges) { h.Height++ }), err: state.ErrParent},
		"proofs": {block: with(func(h *sigma.Header, _ *ledger.BoxChanges) { h.ADProofsRoot[0]++ }), err: state.ErrProofs},
		"digest": {block: with(func(h *sigma.Header, _ *ledger.BoxChanges) { h.StateRoot[0]++ }), rule: consensus.RuleStateDigest},
		"unknown box": {block: with(func(_ *sigma.Header, c *ledger.BoxChanges) {
			c.Spent = append(c.Spent, crypto.Digest{1})
		}), rule: consensus.RuleStateOperation},
		"existing box": {block: with(func(_ *sigma.Header, c *ledger.BoxChanges) {
			c.Created = append(c.Created, c.Created[0])
		}), rule: consensus.RuleStateOperation},
	} {
		_, err := u.Apply(test.block.header, test.block.changes, nil)
		if test.err != nil {
			require.ErrorIs(t, err, test.err, name)
		} else {
			requireRule(t, test.rule, err)
		}
		require.Equal(t, version, u.Version(), name)
		require.Equal(t, before, contents(t, db), name)
	}
	_, err := u.Apply(good.header, good.changes, nil)
	require.NoError(t, err)
}

// A view keeps its state while blocks are applied and undone.
func TestView(t *testing.T) {
	t.Parallel()
	db := memory(t)
	u := open(t, db, params.Devnet(), state.DefaultKeepVersions)
	m := newMaker(2)
	for range 5 {
		b := m.block(t, u)
		_, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
	}
	view, err := u.View()
	require.NoError(t, err)
	defer view.Close()
	version, boxes := u.Version(), maps.Clone(m.boxes)
	done := make(chan error)
	blocks := 20
	go func() {
		for range blocks {
			for id := range boxes {
				if _, err := view.Box(id); err != nil {
					done <- err
					return
				}
			}
		}
		done <- nil
	}()
	for range blocks {
		b := m.block(t, u)
		_, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
	}
	require.NoError(t, u.Rollback(crypto.Digest{}, nil))
	require.NoError(t, <-done)
	require.Equal(t, version, view.Version())
}

// A lower number of versions applies to blocks that are already there.
func TestKeepFewerVersions(t *testing.T) {
	t.Parallel()
	db := memory(t)
	u := open(t, db, params.Devnet(), 10)
	m := newMaker(3)
	const blocks = 10
	ids := make([]crypto.Digest, 0, blocks)
	for range blocks {
		b := m.block(t, u)
		_, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
		ids = append(ids, b.header.ID)
	}
	u = open(t, db, params.Devnet(), 3)
	require.ErrorIs(t, u.Rollback(ids[5], nil), state.ErrVersion)
	require.NoError(t, u.Rollback(ids[6], nil))
	u = open(t, db, params.Devnet(), 0)
	require.ErrorIs(t, u.Rollback(ids[5], nil), state.ErrVersion)
	b := m.emptyBlock(t, u)
	_, err := u.Apply(b.header, b.changes, nil)
	require.NoError(t, err)
	require.ErrorIs(t, u.Rollback(ids[6], nil), state.ErrVersion)
}

func (m *maker) emptyBlock(t testing.TB, u *state.UTXO) block {
	t.Helper()
	c := &ledger.BoxChanges{}
	return block{child(t, u, c, m.random.Uint64()), c}
}

// failing makes commits fail once it is set.
type failing struct {
	storage.DB
	fail bool
}

var errCommit = errors.New("commit failed")

type failingBatch struct{ storage.Batch }

func (failingBatch) Commit() error { return errCommit }

func (f *failing) NewBatch() storage.Batch {
	if f.fail {
		return failingBatch{f.DB.NewBatch()}
	}
	return f.DB.NewBatch()
}

func TestFailedCommit(t *testing.T) {
	t.Parallel()
	db := &failing{DB: memory(t)}
	u := open(t, db, params.Devnet(), state.DefaultKeepVersions)
	m := newMaker(4)
	for range 5 {
		b := m.block(t, u)
		_, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
	}
	version := u.Version()
	b := m.block(t, u)
	db.fail = true
	_, err := u.Apply(b.header, b.changes, nil)
	require.ErrorIs(t, err, errCommit)
	require.ErrorIs(t, u.Rollback(crypto.Digest{}, nil), errCommit)
	require.Equal(t, version, u.Version())
	db.fail = false
	_, err = u.Apply(b.header, b.changes, func(batch storage.Batch) {
		batch.Put(storage.ChainMetaKey("test"), []byte{1})
	})
	require.NoError(t, err)
	require.Contains(t, contents(t, db), string(storage.ChainMetaKey("test")))
}
