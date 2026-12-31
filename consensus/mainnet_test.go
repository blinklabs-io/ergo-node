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

package consensus_test

import (
	"fmt"
	"testing"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mainnetHistoryEnd = 1950300

func TestMainnetDifficulty(t *testing.T) {
	t.Parallel()
	// Difficulties from height 844673 on need the headers from this height on.
	const firstShortEpoch = 843648
	ends, err := conformance.MainnetEpochEnds()
	require.NoError(t, err)
	points := map[uint32]consensus.ChainPoint{}
	ancestor := func(height uint32) (consensus.ChainPoint, error) {
		p, ok := points[height]
		if !ok {
			return p, fmt.Errorf("no header at height %d", height)
		}
		return p, nil
	}
	var last uint32
	for _, e := range ends {
		next := min(last+1024, firstShortEpoch)
		if last >= firstShortEpoch {
			next = last + 128
		}
		require.Equal(t, next, e.Height)
		last = next
		p := consensus.ChainPoint{Height: e.Height, Timestamp: e.Timestamp, NBits: e.NBits}
		points[e.Height] = p
		d, err := consensus.RequiredDifficulty(params.Mainnet(), p, ancestor)
		require.NoError(t, err, e.Height)
		require.Equal(t, consensus.DecodeCompact(e.NextNBits), d, e.Height)
	}
	assert.Equal(t, uint32(mainnetHistoryEnd-mainnetHistoryEnd%128), last)
}

func TestMainnetVoting(t *testing.T) {
	t.Parallel()
	epochs, err := conformance.MainnetVotingEpochs()
	require.NoError(t, err)
	n := params.Mainnet()
	length := int32(n.Voting.EpochLength) //nolint:gosec // small
	require.Len(t, epochs, mainnetHistoryEnd/int(length))
	state := consensus.NewVotingState(n)
	for i, e := range epochs {
		require.Equal(t, int32(i+1)*length, e.Height) //nolint:gosec // small
		h := &sigma.Header{Version: e.Version, Height: e.Height, Votes: [3]byte(unhex(t, e.Votes))}
		x := &ledger.Extension{}
		for _, f := range e.Fields {
			x.Fields = append(x.Fields, ledger.ExtensionField{Key: [2]byte(unhex(t, f[0])), Value: unhex(t, f[1])})
		}
		counted := tally(e.Tally)
		require.Len(t, state.Votes, len(counted), e.Height)
		for j, c := range counted {
			require.Equal(t, state.Votes[j].ID, c.ID, e.Height)
		}
		state.Votes = counted
		state, err = state.Apply(n, h, x)
		require.NoError(t, err, e.Height)
	}
	assert.Equal(t, int32(mainnetHistoryEnd)/length*length, state.Parameters.Height)
}
