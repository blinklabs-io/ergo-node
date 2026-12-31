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

package params_test

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reference is the reference node's answer to the "params" request.
type reference struct {
	RuleActivationHeights struct {
		DataInputsUnique    uint32
		RentDistinctOutputs uint32
	}
	Networks map[string]struct {
		Chain struct {
			ProtocolVersion       uint8
			AddressPrefix         uint8
			EpochLength           uint32
			Eip37EpochLength      uint32
			UseLastEpochs         int
			GenesisID             string
			GenesisStateDigestHex string
			InitialDifficultyHex  string
			MakeSnapshotEvery     uint32
			NoPremineProof        []string
			FoundersPubkeys       []string
			PowScheme             struct{ K, N int }
			Monetary              struct {
				FixedRatePeriod, EpochLength, MinerRewardDelay      uint32
				FixedRate, FoundersInitialReward, OneEpochReduction uint64
			}
			Reemission struct {
				EmissionNftID, ReemissionTokenID, ReemissionNftID string
				ActivationHeight, ReemissionStartHeight           uint32
				InjectionBoxBytesEncoded                          string
			}
			Voting struct {
				VotingLength, SoftForkEpochs, ActivationEpochs uint32
				Version2ActivationHeight                       uint32
				Version2ActivationDifficultyHex                string
			}
		}
		BlockIntervalMillis int64
		MagicBytes          []int
		P2PAddress          string
		APIAddress          string
		KnownPeers          []string
		Checkpoint          *struct {
			Height  uint32
			BlockID string
		}
	}
}

func loadReference(t *testing.T) reference {
	t.Helper()
	responses, err := conformance.Responses[reference]("params")
	require.NoError(t, err)
	require.Len(t, responses, 1)
	require.Len(t, responses[0].Networks, 3)
	return responses[0]
}

func hexID(id *params.ID) string {
	if id == nil {
		return ""
	}
	return hex.EncodeToString(id[:])
}

func TestNetworksMatchReference(t *testing.T) {
	t.Parallel()
	for name, want := range loadReference(t).Networks {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := params.ByName(name)
			require.NoError(t, err)
			c := want.Chain

			assert.Equal(t, name, got.Name)
			assert.Equal(t, c.ProtocolVersion, got.ProtocolVersion)
			assert.Equal(t, c.AddressPrefix, got.AddressPrefix)
			assert.Equal(t, time.Duration(want.BlockIntervalMillis)*time.Millisecond, got.BlockInterval)
			assert.Equal(t, c.MakeSnapshotEvery, got.SnapshotInterval)
			assert.Equal(t, c.NoPremineProof, got.NoPremineProof)
			require.Len(t, want.MagicBytes, len(got.Magic))
			for i, b := range want.MagicBytes {
				assert.Equal(t, b, int(got.Magic[i]))
			}
			founders := make([]string, 0, len(got.FounderKeys))
			for _, key := range got.FounderKeys {
				founders = append(founders, hex.EncodeToString(key[:]))
			}
			assert.Equal(t, c.FoundersPubkeys, founders)

			assert.Equal(t, c.GenesisID, hexID(got.GenesisID))
			assert.Equal(t, c.GenesisStateDigestHex, hex.EncodeToString(got.GenesisStateDigest[:]))

			assert.Equal(t, c.EpochLength, got.Difficulty.EpochLength)
			assert.Equal(t, c.Eip37EpochLength, got.Difficulty.EIP37EpochLength)
			assert.Equal(t, c.UseLastEpochs, got.Difficulty.LastEpochs)
			assert.Equal(t, c.InitialDifficultyHex, hex.EncodeToString(got.Difficulty.Initial))
			assert.Equal(t, c.PowScheme.K, got.PoW.K)
			assert.Equal(t, c.PowScheme.N, got.PoW.N)

			// Package consensus tests the initial values of the vote.
			assert.Equal(t, params.Voting{
				EpochLength:      c.Voting.VotingLength,
				SoftForkEpochs:   c.Voting.SoftForkEpochs,
				ActivationEpochs: c.Voting.ActivationEpochs,

				InitialBlockVersion:  got.Voting.InitialBlockVersion,
				InitialDisabledRules: got.Voting.InitialDisabledRules,
			}, got.Voting)
			assert.Equal(t, c.Voting.Version2ActivationHeight, got.Version2.ActivationHeight)
			assert.Equal(t, c.Voting.Version2ActivationDifficultyHex, hex.EncodeToString(got.Version2.Difficulty))

			assert.Equal(t, params.Monetary{
				FixedRatePeriod:   c.Monetary.FixedRatePeriod,
				FixedRate:         c.Monetary.FixedRate,
				FoundersReward:    c.Monetary.FoundersInitialReward,
				EpochLength:       c.Monetary.EpochLength,
				OneEpochReduction: c.Monetary.OneEpochReduction,
				MinerRewardDelay:  c.Monetary.MinerRewardDelay,
			}, got.Monetary)

			r := got.Reemission
			assert.Equal(t, c.Reemission.EmissionNftID, hexID(r.EmissionNFT))
			assert.Equal(t, c.Reemission.ReemissionTokenID, hexID(r.Token))
			assert.Equal(t, c.Reemission.ReemissionNftID, hexID(r.NFT))
			assert.Equal(t, c.Reemission.ActivationHeight, r.ActivationHeight)
			assert.Equal(t, c.Reemission.ReemissionStartHeight, r.StartHeight)
			assert.Equal(t, c.Reemission.InjectionBoxBytesEncoded, hex.EncodeToString(r.InjectionBox))

			assert.Equal(t, want.P2PAddress, got.P2PAddress)
			assert.Equal(t, want.APIAddress, got.APIAddress)
			assert.ElementsMatch(t, want.KnownPeers, got.KnownPeers)
			if want.Checkpoint == nil {
				assert.Nil(t, got.Checkpoint)
				return
			}
			require.NotNil(t, got.Checkpoint)
			assert.Equal(t, want.Checkpoint.Height, got.Checkpoint.Height)
			assert.Equal(t, want.Checkpoint.BlockID, hexID(&got.Checkpoint.BlockID))
		})
	}
}

func TestRuleActivationHeightsMatchReference(t *testing.T) {
	t.Parallel()
	want := loadReference(t).RuleActivationHeights
	assert.EqualValues(t, want.DataInputsUnique, params.DataInputsUniqueHeight)
	assert.EqualValues(t, want.RentDistinctOutputs, params.RentDistinctOutputsHeight)
}

func TestEIP37AppliesToMainnetOnly(t *testing.T) {
	t.Parallel()
	assert.EqualValues(t, 844_673, params.Mainnet().Difficulty.EIP37ActivationHeight)
	assert.Zero(t, params.Testnet().Difficulty.EIP37ActivationHeight)
	assert.Zero(t, params.Devnet().Difficulty.EIP37ActivationHeight)
}

func TestByNameRejectsUnknownNetwork(t *testing.T) {
	t.Parallel()
	_, err := params.ByName("Mainnet")
	require.ErrorIs(t, err, params.ErrUnknownNetwork)
}

func TestNetworksAreIndependentCopies(t *testing.T) {
	t.Parallel()
	params.Mainnet().Difficulty.Initial[0] = 0xff
	params.Mainnet().KnownPeers[0] = "changed"
	assert.NotEqual(t, byte(0xff), params.Mainnet().Difficulty.Initial[0])
	assert.NotEqual(t, "changed", params.Mainnet().KnownPeers[0])
}
