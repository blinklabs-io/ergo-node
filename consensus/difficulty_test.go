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
	"encoding/hex"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferenceDifficulty(t *testing.T) {
	t.Parallel()
	type request struct {
		Name        string      `json:"name"`
		Op          string      `json:"op"`
		Network     string      `json:"network"`
		Algorithm   string      `json:"algorithm"`
		EpochLength uint32      `json:"epochLength"`
		Headers     [][3]uint64 `json:"headers"`
		Decode      []uint32    `json:"decode"`
		Encode      []string    `json:"encode"`
	}
	type response struct {
		Error      *string  `json:"error"`
		Difficulty string   `json:"difficulty"`
		Decoded    []string `json:"decoded"`
		Encoded    []string `json:"encoded"`
	}
	requests, err := conformance.Requests[request]("difficulty")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("difficulty")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	for i, req := range requests {
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			if req.Op == "nBits" {
				for j, compact := range req.Decode {
					assert.Equal(t, want.Decoded[j], DecodeCompact(compact).String(), "%08x", compact)
				}
				for j, decimal := range req.Encode {
					d, ok := new(big.Int).SetString(decimal, 10)
					require.True(t, ok)
					compact, err := hex.DecodeString(want.Encoded[j])
					require.NoError(t, err)
					assert.Equal(t, new(big.Int).SetBytes(compact).Uint64(), uint64(EncodeCompact(d)), decimal)
				}
				return
			}
			network, err := params.ByName(req.Network)
			require.NoError(t, err)
			a := adjustment{
				interval:    network.BlockInterval,
				epochLength: req.EpochLength,
				initial:     new(big.Int).SetBytes(network.Difficulty.Initial),
			}
			points := make([]ChainPoint, len(req.Headers))
			for j, h := range req.Headers {
				points[j] = ChainPoint{Height: uint32(h[0]), Timestamp: h[1], NBits: uint32(h[2])}
			}
			calculate := a.interpolated
			if req.Algorithm == "eip37" {
				calculate = a.eip37
			}
			d, err := calculate(points)
			if want.Error != nil {
				require.Error(t, err, "the reference node: %s", *want.Error)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want.Difficulty, d.String())
		})
	}
}

// Two branches that part before the start of an epoch have their own difficulty.
func TestRequiredDifficultyOfFork(t *testing.T) {
	t.Parallel()
	network := params.Testnet()
	epoch := network.Difficulty.EpochLength
	branch := func(blockTime time.Duration) func(uint32) (ChainPoint, error) {
		return func(height uint32) (ChainPoint, error) {
			elapsed := uint64(height) * uint64(network.BlockInterval.Milliseconds())
			if height > epoch {
				elapsed += uint64(height-epoch) * uint64((blockTime - network.BlockInterval).Milliseconds())
			}
			return ChainPoint{Height: height, Timestamp: elapsed, NBits: EncodeCompact(big.NewInt(1 << 40))}, nil
		}
	}
	required := func(blockTime time.Duration) *big.Int {
		ancestor := branch(blockTime)
		parent, err := ancestor(3 * epoch)
		require.NoError(t, err)
		d, err := RequiredDifficulty(network, parent, ancestor)
		require.NoError(t, err)
		return d
	}
	steady, slow := required(network.BlockInterval), required(2*network.BlockInterval)
	assert.Equal(t, big.NewInt(1<<40), steady)
	assert.Negative(t, slow.Cmp(steady))
}

func TestRequiredDifficultyWithoutAncestor(t *testing.T) {
	t.Parallel()
	network := params.Testnet()
	missing := errors.New("missing")
	_, err := RequiredDifficulty(network, ChainPoint{Height: 256, NBits: 1 << 24}, func(uint32) (ChainPoint, error) {
		return ChainPoint{}, missing
	})
	require.ErrorIs(t, err, missing)
}
