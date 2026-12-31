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
	"encoding/hex"
	"errors"
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type votingRequest struct {
	Name        string      `json:"name"`
	Op          string      `json:"op"`
	Network     string      `json:"network"`
	Height      int32       `json:"height"`
	ForkVote    bool        `json:"forkVote"`
	EpochHeight int32       `json:"epochHeight"`
	Table       [][2]int32  `json:"table"`
	Votes       [][2]int32  `json:"votes"`
	Proposed    string      `json:"proposed"`
	Rules       string      `json:"rules"`
	Header      string      `json:"header"`
	Extension   [][2]string `json:"extension"`
}

type votingResponse struct {
	Error          string           `json:"error"`
	EpochHeight    int32            `json:"epochHeight"`
	Table          [][2]int32       `json:"table"`
	Votes          [][2]int32       `json:"votes"`
	Proposed       string           `json:"proposed"`
	Activated      string           `json:"activated"`
	Rules          string           `json:"rules"`
	MandatoryRules []consensus.Rule `json:"mandatoryRules"`
	OptionalRules  []consensus.Rule `json:"optionalRules"`
	ScriptRules    []consensus.Rule `json:"scriptRules"`
}

func table(pairs [][2]int32) map[consensus.ParameterID]int32 {
	values := map[consensus.ParameterID]int32{}
	for _, p := range pairs {
		values[consensus.ParameterID(p[0])] = p[1] //nolint:gosec // one byte
	}
	return values
}

func tally(pairs [][2]int32) consensus.Tally {
	t := make(consensus.Tally, 0, len(pairs))
	for _, p := range pairs {
		t = append(t, consensus.VoteCount{ID: consensus.ParameterID(p[0]), Votes: p[1]}) //nolint:gosec // one byte
	}
	return t
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func readUpdate(t *testing.T, s string) (consensus.RuleUpdate, error) {
	t.Helper()
	return consensus.ReadRuleUpdate(codec.NewReader(unhex(t, s)))
}

func writeUpdate(t *testing.T, u consensus.RuleUpdate) string {
	t.Helper()
	var w codec.Writer
	require.NoError(t, u.Write(&w))
	return hex.EncodeToString(w.Result())
}

// rules returns a state's rules with changes, which only an epoch can make.
func rules(t *testing.T, n *params.Network, changes string) consensus.Rules {
	t.Helper()
	h, err := ledger.ReadHeader(codec.NewReader(unhex(t, epochHeader(t))))
	require.NoError(t, err)
	h.Votes = [3]byte{}
	h.Height = int32(n.Voting.EpochLength) //nolint:gosec // small
	h.Version = 1
	state, err := consensus.NewVotingState(n).Apply(n, h, &ledger.Extension{Fields: []ledger.ExtensionField{
		{Key: [2]byte{0, 123}, Value: []byte{0, 0, 0, 1}},
		{Key: [2]byte{2, 0}, Value: unhex(t, changes)},
	}})
	require.NoError(t, err)
	return state.Rules
}

func epochHeader(t *testing.T) string {
	t.Helper()
	requests, err := conformance.Requests[votingRequest]("voting")
	require.NoError(t, err)
	for _, r := range requests {
		if r.Header != "" {
			return r.Header
		}
	}
	t.Fatal("no header")
	return ""
}

func TestReferenceVoting(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[votingRequest]("voting")
	require.NoError(t, err)
	responses, err := conformance.Responses[votingResponse]("voting")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	for i, request := range requests {
		want := responses[i]
		t.Run(request.Name, func(t *testing.T) {
			t.Parallel()
			n, err := params.ByName(request.Network)
			require.NoError(t, err)
			switch request.Op {
			case "launch":
				checkLaunch(t, n, want)
			case "parameters":
				checkNext(t, n, request, want)
			case "voting":
				checkApply(t, n, request, want)
			default:
				t.Fatalf("unknown operation %q", request.Op)
			}
		})
	}
}

func checkLaunch(t *testing.T, n *params.Network, want votingResponse) {
	t.Helper()
	state := consensus.NewVotingState(n)
	assert.Equal(t, want.EpochHeight, state.Parameters.Height)
	assert.Equal(t, table(want.Table), state.Parameters.Values)
	assert.Equal(t, want.Proposed, writeUpdate(t, state.Parameters.Proposed))
	for rule := consensus.Rule(0); rule < 999; rule++ {
		var w codec.Writer
		require.NoError(t, consensus.RuleUpdate{Disabled: []consensus.Rule{rule}}.Write(&w))
		_, err := consensus.ReadRuleUpdate(codec.NewReader(w.Result()))
		if err != nil {
			assert.Contains(t, want.MandatoryRules, rule)
		} else {
			assert.NotContains(t, want.MandatoryRules, rule)
		}
	}
	assert.Contains(t, want.OptionalRules, consensus.RuleVotesUnknown)
}

func checkNext(t *testing.T, n *params.Network, request votingRequest, want votingResponse) {
	t.Helper()
	proposed, err := readUpdate(t, request.Proposed)
	var got consensus.Parameters
	var activated consensus.RuleUpdate
	if err == nil {
		before := consensus.Parameters{Values: table(request.Table)}
		got, activated, err = before.Next(n, request.Height, request.ForkVote, tally(request.Votes), proposed)
		assert.Equal(t, table(request.Table), before.Values)
	}
	var w codec.Writer
	if err == nil {
		// The answer holds the activated update, so writing it can fail too.
		err = activated.Write(&w)
	}
	if want.Error != "" {
		require.Error(t, err, want.Error)
		return
	}
	require.NoError(t, err)
	assert.Equal(t, table(want.Table), got.Values)
	assert.Equal(t, request.Height, got.Height)
	assert.Equal(t, want.Activated, hex.EncodeToString(w.Result()))
}

func checkApply(t *testing.T, n *params.Network, request votingRequest, want votingResponse) {
	t.Helper()
	header, err := ledger.ReadHeader(codec.NewReader(unhex(t, request.Header)))
	require.NoError(t, err)
	proposed, err := readUpdate(t, request.Proposed)
	require.NoError(t, err)
	before := &consensus.VotingState{
		Parameters: consensus.Parameters{
			Height: request.EpochHeight, Values: table(request.Table), Proposed: proposed,
		},
		Rules: rules(t, n, request.Rules),
		Votes: tally(request.Votes),
	}
	var extension *ledger.Extension
	if request.Extension != nil {
		extension = &ledger.Extension{HeaderID: header.ID}
		for _, f := range request.Extension {
			extension.Fields = append(extension.Fields, ledger.ExtensionField{
				Key: [2]byte(unhex(t, f[0])), Value: unhex(t, f[1]),
			})
		}
	}
	got, err := before.Apply(n, header, extension)
	assert.Equal(t, table(request.Table), before.Parameters.Values)
	assert.Equal(t, tally(request.Votes), before.Votes)
	if err != nil {
		require.NotEmpty(t, want.Error, "%v", err)
		return
	}
	// The answer holds both updates, so writing them can fail too.
	var proposedNow, rulesNow codec.Writer
	err = errors.Join(got.Parameters.Proposed.Write(&proposedNow), got.Rules.Changes().Write(&rulesNow))
	if want.Error != "" {
		require.Error(t, err, want.Error)
		return
	}
	require.NoError(t, err)
	assert.Equal(t, want.EpochHeight, got.Parameters.Height)
	assert.Equal(t, table(want.Table), got.Parameters.Values)
	assert.Equal(t, want.Proposed, hex.EncodeToString(proposedNow.Result()))
	assert.Equal(t, want.Rules, hex.EncodeToString(rulesNow.Result()))
	assert.Equal(t, tally(want.Votes), got.Votes)
}

func TestVotingWithoutParameters(t *testing.T) {
	t.Parallel()
	next, _, err := consensus.Parameters{}.Next(params.Mainnet(), 1024, true, nil, consensus.RuleUpdate{})
	require.NoError(t, err)
	assert.Equal(t, int32(1024), next.Values[consensus.SoftForkStartingHeight])
}

func FuzzReadRuleUpdate(f *testing.F) {
	for _, s := range []string{"0000", "02d701990300", "02d70199030307010311080103120b010310"} {
		data, err := hex.DecodeString(s)
		require.NoError(f, err)
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		u, err := consensus.ReadRuleUpdate(codec.NewReader(data))
		if err != nil {
			return
		}
		var w codec.Writer
		if err := u.Write(&w); err != nil {
			return
		}
		again, err := consensus.ReadRuleUpdate(codec.NewReader(w.Result()))
		require.NoError(t, err)
		require.Equal(t, u, again)
	})
}
