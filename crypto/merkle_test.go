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

package crypto_test

import (
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func unhexAll(t testing.TB, in []string) [][]byte {
	t.Helper()
	out := make([][]byte, len(in))
	for i, s := range in {
		out[i] = unhex(t, s)
	}
	return out
}

type exchange[Q, A any] struct {
	request  Q
	response A
}

// suite returns the requests of a suite with their answers.
func suite[Q, A any](t testing.TB, name string) []exchange[Q, A] {
	t.Helper()
	requests, err := conformance.Requests[Q](name)
	require.NoError(t, err)
	responses, err := conformance.Responses[A](name)
	require.NoError(t, err)
	require.NotEmpty(t, requests)
	require.Len(t, responses, len(requests))
	out := make([]exchange[Q, A], 0, len(requests))
	for i := range min(len(requests), len(responses)) {
		out = append(out, exchange[Q, A]{requests[i], responses[i]})
	}
	return out
}

func TestHashes(t *testing.T) {
	t.Parallel()
	cases := suite[struct{ Name, Bytes string }, struct{ Blake2b256, SHA256 string }](t, "hash")
	for _, c := range cases {
		q, want := c.request, c.response
		data := unhex(t, q.Bytes)
		b, s := crypto.Blake2b256(data), crypto.SHA256(data)
		assert.Equal(t, want.Blake2b256, hex.EncodeToString(b[:]), q.Name)
		assert.Equal(t, want.SHA256, hex.EncodeToString(s[:]), q.Name)
		half := len(data) / 2
		assert.Equal(t, b, crypto.Blake2b256(data[:half], data[half:]), q.Name)
	}
}

type merkleRequest struct {
	Name    string
	Leaves  []string
	Indices []int
}

type merkleResponse struct {
	Root   string
	Proofs []json.RawMessage
	Batch  *string
}

func TestMerkleTree(t *testing.T) {
	t.Parallel()
	cases := suite[merkleRequest, merkleResponse](t, "merkle")
	for _, c := range cases {
		q, want := c.request, c.response
		t.Run(q.Name, func(t *testing.T) {
			t.Parallel()
			tree := crypto.NewMerkleTree(unhexAll(t, q.Leaves))
			root := tree.Root()
			assert.Equal(t, want.Root, hex.EncodeToString(root[:]))

			require.Len(t, want.Proofs, len(q.Leaves))
			for k := range q.Leaves {
				proof, err := tree.Proof(k)
				require.NoError(t, err)
				got, err := json.Marshal(proof)
				require.NoError(t, err)
				assert.JSONEq(t, string(want.Proofs[k]), string(got))

				var read crypto.MerkleProof
				require.NoError(t, json.Unmarshal(got, &read))
				assert.True(t, read.Verify(root))
				assert.False(t, read.Verify(crypto.Digest{}))
				read.Leaf = append(read.Leaf, 0)
				assert.False(t, read.Verify(root))
			}

			batch, err := tree.BatchProof(q.Indices)
			if want.Batch == nil {
				require.ErrorIs(t, err, crypto.ErrMerkleIndex)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, *want.Batch, hex.EncodeToString(batch.Encode()))
			assert.True(t, batch.Verify(root))
		})
	}
}

func TestMerkleProofOfMissingLeaf(t *testing.T) {
	t.Parallel()
	tree := crypto.NewMerkleTree([][]byte{{1}, {2}, {3}})
	for _, i := range []int{-1, 3} {
		_, err := tree.Proof(i)
		require.ErrorIs(t, err, crypto.ErrMerkleIndex)
	}
}

func TestMerkleProofsWithEqualLeaves(t *testing.T) {
	t.Parallel()
	// Eight different leaves of ten: the reference node counts eight.
	leaves := [][]byte{{0}, {1}, {2}, {3}, {4}, {5}, {6}, {7}, {7}, {7}}
	tree := crypto.NewMerkleTree(leaves)
	for i := range leaves {
		proof, err := tree.Proof(i)
		require.NoError(t, err)
		assert.True(t, proof.Verify(tree.Root()), i)
	}
	batch, err := tree.BatchProof([]int{0, 8, 9})
	require.NoError(t, err)
	assert.True(t, batch.Verify(tree.Root()))
}

func TestMerkleProofJSONRejects(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`{"leafData":"0g","levels":[]}`,
		`{"leafData":"00","levels":[["00",0]]}`,
		`{"leafData":"00","levels":[["zz",0]]}`,
		`{"leafData":"00","levels":[["",2]]}`,
		`{"leafData":"00","levels":[["",-1]]}`,
		`{"leafData":"00","levels":[[""]]}`,
		`{"leafData":"00","levels":[[0,""]]}`,
		`[]`,
	} {
		var p crypto.MerkleProof
		require.ErrorIs(t, json.Unmarshal([]byte(in), &p), crypto.ErrMerkleProof, in)
	}
}

func TestMerkleProofIsACopy(t *testing.T) {
	t.Parallel()
	tree := crypto.NewMerkleTree([][]byte{{0}, {1}})
	proof, err := tree.Proof(0)
	require.NoError(t, err)
	proof.Leaf[0]++
	proof.Levels[0].Sibling[0]++

	proof, err = tree.Proof(0)
	require.NoError(t, err)
	assert.True(t, proof.Verify(tree.Root()))
	batch, err := tree.BatchProof([]int{1})
	require.NoError(t, err)
	assert.True(t, batch.Verify(tree.Root()))
}

func TestBatchMerkleProofIsCanonical(t *testing.T) {
	t.Parallel()
	tree := crypto.NewMerkleTree([][]byte{{0}, {1}, {2}, {3}})
	root := tree.Root()
	proof := func() crypto.BatchMerkleProof {
		p, err := tree.BatchProof([]int{0, 2})
		require.NoError(t, err)
		require.True(t, p.Verify(root))
		return p
	}

	p := proof()
	p.Leaves[0], p.Leaves[1] = p.Leaves[1], p.Leaves[0]
	assert.False(t, p.Verify(root), "order")

	p = proof()
	p.Leaves[1].Index = p.Leaves[0].Index
	assert.False(t, p.Verify(root), "repeated index")

	p = proof()
	p.Leaves[1].Index += 4
	assert.False(t, p.Verify(root), "index beyond the tree")

	p = proof()
	p.Siblings[0].Right = !p.Siblings[0].Right
	assert.False(t, p.Verify(root), "side")
}

func TestBatchMerkleProof(t *testing.T) {
	t.Parallel()
	cases := suite[
		struct{ Name, Root, Batch string },
		struct {
			Valid          bool
			Written, Error string
		},
	](t, "merkleproof")
	for _, c := range cases {
		q, want := c.request, c.response
		t.Run(q.Name, func(t *testing.T) {
			t.Parallel()
			proof, err := crypto.DecodeBatchMerkleProof(unhex(t, q.Batch))
			if want.Written == "" {
				require.NotEmpty(t, want.Error)
				require.ErrorIs(t, err, crypto.ErrMerkleProof)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want.Written, hex.EncodeToString(proof.Encode()))
			var root crypto.Digest
			copy(root[:], unhex(t, q.Root))
			// The reference node fails with an error on some proofs that are too short.
			assert.Equal(t, want.Valid, proof.Verify(root), want.Error)
		})
	}
}

func TestCorpusRoots(t *testing.T) {
	t.Parallel()
	blocks, err := conformance.Corpus()
	require.NoError(t, err)
	versions := map[byte]bool{}
	for _, b := range blocks {
		versions[b.Version] = true
		t.Run(b.Entry.Name(), func(t *testing.T) {
			t.Parallel()
			// Witness identifiers joined the tree with block version 2.
			leaves := unhexAll(t, b.TransactionIDs)
			if b.Version > 1 {
				leaves = append(leaves, unhexAll(t, b.WitnessIDs)...)
			}
			tree := crypto.NewMerkleTree(leaves)
			root := tree.Root()
			assert.Equal(t, b.TransactionsRoot, hex.EncodeToString(root[:]))
			for i := range leaves {
				proof, err := tree.Proof(i)
				require.NoError(t, err)
				assert.True(t, proof.Verify(root))
			}

			var fields [][]byte
			for _, f := range b.ExtensionFields {
				key := unhex(t, f[0])
				fields = append(fields, append(append([]byte{byte(len(key))}, key...), unhex(t, f[1])...))
			}
			root = crypto.NewMerkleTree(fields).Root()
			assert.Equal(t, b.ExtensionRoot, hex.EncodeToString(root[:]))

			section := codec.NewReader(unhex(t, b.ADProofs))
			_, err := section.Bytes(crypto.DigestSize)
			require.NoError(t, err)
			size, err := section.Uint31()
			require.NoError(t, err)
			proofs, err := section.Bytes(int(size))
			require.NoError(t, err)
			require.Zero(t, section.Remaining())
			root = crypto.Blake2b256(proofs)
			assert.Equal(t, b.ADProofsRoot, hex.EncodeToString(root[:]))
		})
	}
	for v := byte(1); v <= 4; v++ {
		assert.True(t, versions[v], "no block of version %d", v)
	}
}

func FuzzDecodeBatchMerkleProof(f *testing.F) {
	cases := suite[struct{ Root, Batch string }, struct{}](f, "merkleproof")
	for _, c := range cases {
		f.Add(unhex(f, c.request.Batch))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		proof, err := crypto.DecodeBatchMerkleProof(data)
		if err != nil {
			return
		}
		assert.Equal(t, data, proof.Encode())
		proof.Verify(crypto.Digest{})
	})
}
