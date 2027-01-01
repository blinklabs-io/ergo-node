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

package avltree_test

import (
	"encoding/binary"
	"errors"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/blinklabs-io/ergo-node/avltree"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nodeMap map[crypto.Digest][]byte

func (m nodeMap) Node(label crypto.Digest) ([]byte, error) {
	data, ok := m[label]
	if !ok {
		return nil, errors.New("no such node")
	}
	return data, nil
}

// apply checks that nothing is added twice or removed without being there.
func (m nodeMap) apply(t *testing.T, added, removed []avltree.StoredNode) {
	t.Helper()
	for _, n := range removed {
		require.Equal(t, m[n.Label], n.Data)
		delete(m, n.Label)
	}
	for _, n := range added {
		require.NotContains(t, m, n.Label)
		m[n.Label] = n.Data
	}
}

func storedConfig() avltree.Config { return avltree.Config{KeyLength: avltree.StoredKeyLength} }

func randomKey(r *rand.Rand, keys uint64) []byte {
	id := crypto.Blake2b256(binary.BigEndian.AppendUint64(nil, r.Uint64N(keys)))
	return id[:]
}

func randomOperation(r *rand.Rand, keys uint64) avltree.Operation {
	kinds := []avltree.OperationKind{
		avltree.Lookup, avltree.Insert, avltree.Insert, avltree.Update, avltree.InsertOrUpdate,
		avltree.Remove, avltree.Remove, avltree.RemoveIfExists,
	}
	return avltree.Operation{
		Kind:  kinds[r.IntN(len(kinds))],
		Key:   randomKey(r, keys),
		Value: make([]byte, r.IntN(3)),
	}
}

// A tree that is loaded in parts behaves like one that is in memory, and the stored nodes
// are exactly those of the tree.
func TestStoredTree(t *testing.T) {
	t.Parallel()
	for _, keys := range []uint64{3, 40, 2000} {
		for levels := range 4 {
			r := rand.New(rand.NewPCG(keys, uint64(levels))) //nolint:gosec // repeatable
			whole, err := avltree.NewProver(storedConfig())
			require.NoError(t, err)
			nodes := nodeMap{}
			partial, err := avltree.NewProver(storedConfig())
			require.NoError(t, err)
			values := map[string][]byte{}
			for range 60 {
				for range 1 + r.IntN(60) {
					op := randomOperation(r, keys)
					want, wantFound, wantErr := whole.Perform(op)
					got, found, err := partial.Perform(op)
					require.Equal(t, wantErr, err)
					require.Equal(t, wantFound, found)
					require.Equal(t, want, got)
					switch {
					case err != nil || op.Kind == avltree.Lookup:
					case op.Kind == avltree.Remove || op.Kind == avltree.RemoveIfExists:
						delete(values, string(op.Key))
					default:
						values[string(op.Key)] = op.Value
					}
				}
				added, removed := partial.Changes()
				if len(nodes) == 0 {
					// The leaf of the empty tree was never stored.
					removed = nil
				}
				nodes.apply(t, added, removed)
				require.Equal(t, whole.Proof(), partial.Proof())
				require.Equal(t, whole.Digest(), partial.Digest())
				if r.IntN(3) == 0 {
					partial, err = avltree.OpenProver(storedConfig(), partial.Digest(), nodes)
					require.NoError(t, err)
				} else {
					partial.Prune(levels, nodes)
				}
			}
			// One leaf for each key and for the lowest end, and the nodes above them.
			assert.Len(t, nodes, 2*len(values)+1)
			for key, want := range values {
				got, found, err := avltree.Find(nodes, whole.Digest(), []byte(key))
				require.NoError(t, err)
				require.True(t, found)
				require.Equal(t, want, got)
			}
			_, found, err := avltree.Find(nodes, whole.Digest(), randomKey(r, 1<<60))
			require.NoError(t, err)
			require.False(t, found)
		}
	}
}

func TestStoredTreeErrors(t *testing.T) {
	t.Parallel()
	p, err := avltree.NewProver(storedConfig())
	require.NoError(t, err)
	r := rand.New(rand.NewPCG(1, 1)) //nolint:gosec // repeatable
	for range 20 {
		_, _, err := p.Perform(avltree.Operation{Kind: avltree.InsertOrUpdate, Key: randomKey(r, 1000)})
		require.NoError(t, err)
	}
	nodes := nodeMap{}
	added, _ := p.Changes()
	nodes.apply(t, added, nil)
	p.Proof()
	digest := p.Digest()
	root := crypto.Digest(digest[:crypto.DigestSize])
	lookup := avltree.Operation{Kind: avltree.Lookup, Key: randomKey(r, 1000)}
	data := nodes[root]
	require.NotEmpty(t, data)
	last := len(data) - 1
	for name, data := range map[string][]byte{
		"empty":          {},
		"unknown kind":   append([]byte{2}, data[1:]...),
		"short":          data[:last],
		"another node":   append(slices.Clone(data[:last]), data[last]+1),
		"length of leaf": append([]byte{1}, make([]byte, 64+5)...),
	} {
		broken := maps.Clone(nodes)
		broken[root] = data
		q, err := avltree.OpenProver(storedConfig(), digest, broken)
		require.NoError(t, err)
		_, _, err = q.Perform(lookup)
		require.ErrorIs(t, err, avltree.ErrStored, name)
		_, _, err = avltree.Find(broken, digest, lookup.Key)
		require.ErrorIs(t, err, avltree.ErrStored, name)
	}
	_, err = avltree.OpenProver(avltree.Config{KeyLength: 31}, digest, nodes)
	require.Error(t, err)
}
