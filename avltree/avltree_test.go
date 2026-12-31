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
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/blinklabs-io/ergo-node/avltree"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type request struct {
	Name          string      `json:"name"`
	Op            string      `json:"op"`
	KeyLength     int32       `json:"keyLength"`
	ValueLength   *int32      `json:"valueLength"`
	MaxOperations *int32      `json:"maxOperations"`
	MaxRemovals   *int32      `json:"maxRemovals"`
	Digest        string      `json:"digest"`
	Proof         string      `json:"proof"`
	Operations    [][3]string `json:"operations"`
	ProveAfter    []int       `json:"proveAfter"`
}

type response struct {
	Error    string  `json:"error"`
	Accepted bool    `json:"accepted"`
	Results  []any   `json:"results"`
	Digest   *string `json:"digest"`
	Batches  []batch `json:"batches"`
}

type batch struct {
	Proof  string `json:"proof"`
	Digest string `json:"digest"`
}

func (r *request) config() avltree.Config {
	c := avltree.Config{KeyLength: r.KeyLength}
	if r.ValueLength != nil {
		c.ValueLength, c.FixedValueLength = *r.ValueLength, true
	}
	return c
}

func (r *request) limits() *avltree.Limits {
	if r.MaxOperations == nil {
		return nil
	}
	l := &avltree.Limits{Operations: *r.MaxOperations, Removals: *r.MaxOperations}
	if r.MaxRemovals != nil {
		l.Removals = *r.MaxRemovals
	}
	return l
}

var kinds = map[string]avltree.OperationKind{
	"lookup": avltree.Lookup, "insert": avltree.Insert, "update": avltree.Update,
	"insertOrUpdate": avltree.InsertOrUpdate, "remove": avltree.Remove,
	"removeIfExists": avltree.RemoveIfExists, "add": avltree.Add,
}

func unhex(t testing.TB, s string) []byte {
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func operation(t testing.TB, o [3]string) avltree.Operation {
	kind, ok := kinds[o[0]]
	require.True(t, ok, o[0])
	op := avltree.Operation{Kind: kind, Key: unhex(t, o[1])}
	if kind == avltree.Add {
		delta, err := strconv.ParseInt(o[2], 10, 64)
		require.NoError(t, err)
		op.Delta = delta
	} else {
		op.Value = unhex(t, o[2])
	}
	return op
}

// outcome writes the result of an operation as the fixtures do.
func outcome(value []byte, found bool, err error) any {
	switch {
	case err != nil:
		return false
	case !found:
		return nil
	default:
		return hex.EncodeToString(value)
	}
}

func fixtures(t testing.TB) ([]request, []response) {
	requests, err := conformance.Requests[request]("avltree")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("avltree")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	return requests, responses
}

func TestProver(t *testing.T) {
	t.Parallel()
	requests, responses := fixtures(t)
	for i, r := range requests {
		if r.Op != "avlProve" {
			continue
		}
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			p, err := avltree.NewProver(r.config())
			require.NoError(t, err)
			batches := responses[i].Batches
			for j, o := range r.Operations {
				assert.Equal(t, responses[i].Results[j], outcome(p.Perform(operation(t, o))), "%d %v", j, o)
				if !slices.Contains(r.ProveAfter, j) {
					continue
				}
				proof, digest := p.Proof(), p.Digest()
				require.Equal(t, batches[0], batch{hex.EncodeToString(proof), hex.EncodeToString(digest[:])})
				batches = batches[1:]
			}
			assert.Empty(t, batches)
		})
	}
}

func TestVerifier(t *testing.T) {
	t.Parallel()
	requests, responses := fixtures(t)
	for i, r := range requests {
		if r.Op != "avlVerify" {
			continue
		}
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			want := responses[i]
			v, err := avltree.NewVerifier(r.config(), unhex(t, r.Digest), unhex(t, r.Proof), r.limits())
			if want.Error == "" {
				require.Equal(t, want.Accepted, err == nil, "%v", err)
			}
			if err != nil {
				require.ErrorIs(t, err, avltree.ErrProof)
				return
			}
			var results []any
			for _, o := range r.Operations {
				results = append(results, outcome(v.Perform(operation(t, o))))
			}
			digest, err := v.Digest()
			if want.Error != "" {
				// The reference cannot write the digest of such a tree.
				require.ErrorIs(t, err, avltree.ErrHeight)
				return
			}
			assert.Equal(t, want.Results, append([]any{}, results...))
			if want.Digest == nil {
				require.ErrorIs(t, err, avltree.ErrProof)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, *want.Digest, hex.EncodeToString(digest[:]))
		})
	}
}

func TestLongestValue(t *testing.T) {
	t.Parallel()
	const longest = 4 * 1024 * 1024
	for length, valid := range map[int]bool{longest: true, longest + 1: false} {
		value := make([]byte, length)
		label := crypto.Blake2b256([]byte{0, 0}, value, []byte{0xff})
		proof := binary.BigEndian.AppendUint32([]byte{2, 0, 0xff}, uint32(length)) //nolint:gosec // small
		proof = append(append(proof, value...), 4)
		_, err := avltree.NewVerifier(avltree.Config{KeyLength: 1}, append(label[:], 0), proof, nil)
		assert.Equal(t, valid, err == nil, "%d: %v", length, err)
	}
}

func FuzzVerifier(f *testing.F) {
	requests, _ := fixtures(f)
	for i, r := range requests {
		if r.Op == "avlVerify" && i%7 == 0 && len(r.Operations) > 0 && r.KeyLength < 100 {
			o := operation(f, r.Operations[0])
			f.Add(unhex(f, r.Digest), unhex(f, r.Proof), uint8(r.KeyLength), uint8(o.Kind), o.Key) //nolint:gosec // small
		}
	}
	f.Fuzz(func(t *testing.T, digest, proof []byte, keyLength, kind uint8, key []byte) {
		v, err := avltree.NewVerifier(avltree.Config{KeyLength: int32(keyLength)}, digest, proof, nil)
		if err != nil {
			return
		}
		op := avltree.Operation{Kind: avltree.OperationKind(kind), Key: key, Value: []byte{1}, Delta: 1}
		if _, _, err := v.Perform(op); err != nil {
			_, err = v.Digest()
			require.ErrorIs(t, err, avltree.ErrProof)
			return
		}
		if _, err := v.Digest(); err != nil && !errors.Is(err, avltree.ErrHeight) {
			t.Fatal(err)
		}
	})
}
