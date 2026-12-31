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

package consensus

import (
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readHeader(tb testing.TB, encoded string) *sigma.Header {
	tb.Helper()
	data, err := hex.DecodeString(encoded)
	require.NoError(tb, err)
	h, err := ledger.ReadHeader(codec.NewReader(data))
	require.NoError(tb, err)
	return h
}

func TestReferenceProofOfWork(t *testing.T) {
	t.Parallel()
	type request struct {
		Name    string  `json:"name"`
		Op      string  `json:"op"`
		Header  string  `json:"header"`
		Version int8    `json:"version"`
		Heights []int32 `json:"heights"`
	}
	type response struct {
		Error     *string  `json:"error"`
		Message   string   `json:"message"`
		TableSize uint32   `json:"tableSize"`
		Hit       string   `json:"hit"`
		Valid     bool     `json:"valid"`
		Sizes     []uint32 `json:"sizes"`
	}
	pow := params.Mainnet().PoW
	requests, err := conformance.Requests[request]("pow")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("pow")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	verdicts := map[bool]int{}
	for i, req := range requests {
		want := responses[i]
		verdicts[want.Valid]++
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			require.Nil(t, want.Error)
			if req.Op == "tableSize" {
				for j, height := range req.Heights {
					assert.Equal(t, want.Sizes[j], crypto.AutolykosTableSize(pow.N, req.Version, height), "height %d", height)
				}
				return
			}
			h := readHeader(t, req.Header)
			message, err := h.PowMessage()
			require.NoError(t, err)
			assert.Equal(t, want.Message, hex.EncodeToString(message[:]))
			assert.Equal(t, want.TableSize, crypto.AutolykosTableSize(pow.N, h.Version, h.Height))
			hit, err := ProofOfWorkHit(pow, h)
			require.NoError(t, err)
			assert.Equal(t, want.Hit, hit.String())
			if err := CheckProofOfWork(pow, h); want.Valid {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrProofOfWork)
			}
		})
	}
	assert.Greater(t, verdicts[true], 40)
	assert.Greater(t, verdicts[false], 40)
}

func TestCorpusProofOfWork(t *testing.T) {
	t.Parallel()
	blocks, err := conformance.Corpus()
	require.NoError(t, err)
	for _, block := range blocks {
		t.Run(block.Entry.Name(), func(t *testing.T) {
			t.Parallel()
			for _, encoded := range append([]string{block.Header}, block.Parents...) {
				require.NoError(t, CheckProofOfWork(params.Mainnet().PoW, readHeader(t, encoded)))
			}
		})
	}
}

func BenchmarkCheckProofOfWork(b *testing.B) {
	blocks, err := conformance.Corpus()
	require.NoError(b, err)
	for _, height := range []uint32{417791, 1885000} {
		for _, block := range blocks {
			if block.Entry.Network != "mainnet" || block.Height != height {
				continue
			}
			h := readHeader(b, block.Header)
			b.Run("v"+big.NewInt(int64(h.Version)).String(), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if err := CheckProofOfWork(params.Mainnet().PoW, h); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// Scripts can choose every input of the hit, including the number of elements.
func TestAutolykosHitOfOtherSizes(t *testing.T) {
	t.Parallel()
	for _, k := range []int{2, 32} {
		hit := crypto.AutolykosHit(k, nil, []byte("nonce"), binary.BigEndian.AppendUint32(nil, 1), 16)
		assert.Positive(t, hit.Sign())
	}
}
