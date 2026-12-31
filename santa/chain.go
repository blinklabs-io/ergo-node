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

package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
)

const chainSchema = "santa-chain/v1"

// chainEntry holds the fields of an entry that the runner may see. The expected
// answer is not one of them.
type chainEntry struct {
	Kind     string `json:"kind"`
	Settings struct {
		EpochLength      uint32 `json:"epoch_length"`
		LastEpochs       int    `json:"use_last_epochs"`
		BlockIntervalMS  int64  `json:"block_interval_ms"`
		InitialNBits     uint32 `json:"initial_nbits"`
		EIP37Height      uint32 `json:"eip37_activation_height"`
		EIP37EpochLength uint32 `json:"eip37_epoch_length"`
		VotingLength     uint32 `json:"voting_length"`
		SoftForkEpochs   uint32 `json:"soft_fork_epochs"`
		ActivationEpochs uint32 `json:"activation_epochs"`
		Version2Height   uint32 `json:"version2_activation_height"`
	} `json:"settings"`
	Payload json.RawMessage `json:"payload"`
}

type parameterTable struct {
	Table map[consensus.ParameterID]int32 `json:"table"`
}

// voteField is the votes field of a header.
type voteField [3]byte

func (v *voteField) UnmarshalText(text []byte) error {
	if len(text) != hex.EncodedLen(len(v)) {
		return fmt.Errorf("votes of %d characters", len(text))
	}
	_, err := hex.Decode(v[:], text)
	return err
}

// answerChain answers a question about the rules for headers.
func answerChain(raw json.RawMessage) (answer map[string]any) {
	defer func() {
		if p := recover(); p != nil {
			answer = map[string]any{"error": outcomePanicked, "note": fmt.Sprint(p)}
		}
	}()
	var e chainEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return map[string]any{"error": outcomeErrored, "reason": err.Error()}
	}
	respond, ok := chainKinds[e.Kind]
	if !ok {
		return map[string]any{"error": outcomeNotImplemented}
	}
	answer, err := respond(e.network(), e.Payload)
	if err != nil {
		return map[string]any{"error": outcomeErrored, "reason": err.Error()}
	}
	answer["error"] = nil
	return answer
}

// network returns a network with the settings of the entry.
func (e *chainEntry) network() *params.Network {
	s := e.Settings
	return &params.Network{
		BlockInterval: time.Duration(s.BlockIntervalMS) * time.Millisecond,
		Difficulty: params.Difficulty{
			Initial:               consensus.DecodeCompact(s.InitialNBits).Bytes(),
			EpochLength:           s.EpochLength,
			LastEpochs:            s.LastEpochs,
			EIP37ActivationHeight: s.EIP37Height,
			EIP37EpochLength:      s.EIP37EpochLength,
		},
		Version2: params.Version2{ActivationHeight: s.Version2Height},
		Voting: params.Voting{
			EpochLength:      s.VotingLength,
			SoftForkEpochs:   s.SoftForkEpochs,
			ActivationEpochs: s.ActivationEpochs,
		},
	}
}

var chainKinds = map[string]func(*params.Network, json.RawMessage) (map[string]any, error){
	"retargeting":    retargeting,
	"voting":         voting,
	"fork_vote_gate": forkVoteGate,
	"header_votes":   headerVotes,
}

func retargeting(n *params.Network, raw json.RawMessage) (map[string]any, error) {
	var p struct {
		Height  uint32 `json:"target_height"`
		Anchors []struct {
			Height    uint32 `json:"height"`
			Timestamp uint64 `json:"timestamp"`
			NBits     uint32 `json:"nBits"`
		} `json:"anchor_headers"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	anchor := func(height uint32) (consensus.ChainPoint, error) {
		for _, a := range p.Anchors {
			if a.Height == height {
				return consensus.ChainPoint{Height: a.Height, Timestamp: a.Timestamp, NBits: a.NBits}, nil
			}
		}
		return consensus.ChainPoint{}, fmt.Errorf("no header at height %d", height)
	}
	parent, err := anchor(p.Height - 1)
	if err != nil {
		return nil, err
	}
	difficulty, err := consensus.RequiredDifficulty(n, parent, anchor)
	if err != nil {
		return nil, err
	}
	return map[string]any{"nbits": number(consensus.EncodeCompact(difficulty))}, nil
}

func voting(n *params.Network, raw json.RawMessage) (map[string]any, error) {
	var p struct {
		Height     int32          `json:"boundary_height"`
		Parameters parameterTable `json:"current_parameters"`
		Stream     []struct {
			Height int32     `json:"height"`
			Votes  voteField `json:"votes"`
		} `json:"vote_stream"`
		Votes    voteField `json:"boundary_votes"`
		Proposed string    `json:"proposed_update"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	data, err := hex.DecodeString(p.Proposed)
	if err != nil {
		return nil, err
	}
	proposed, err := consensus.ReadRuleUpdate(codec.NewReader(data))
	if err != nil {
		return nil, err
	}
	var tally consensus.Tally
	for _, h := range p.Stream {
		if h.Height%int32(n.Voting.EpochLength) == 0 { //nolint:gosec // small
			tally = consensus.NewTally(h.Votes)
		} else {
			tally = tally.Add(h.Votes)
		}
	}
	forkVote := false
	for _, v := range p.Votes {
		forkVote = forkVote || consensus.ParameterID(v) == consensus.SoftFork //nolint:gosec // signed
	}
	next, activated, err := consensus.Parameters{Values: p.Parameters.Table}.
		Next(n, p.Height, forkVote, tally, proposed)
	if err != nil {
		return nil, err
	}
	var w codec.Writer
	if err := activated.Write(&w); err != nil {
		return nil, err
	}
	table := map[string]any{}
	for id, v := range next.Values {
		table[fmt.Sprint(id)] = number(v)
	}
	return map[string]any{
		"parameters":       map[string]any{"table": table},
		"activated_update": hex.EncodeToString(w.Result()),
	}, nil
}

func forkVoteGate(n *params.Network, raw json.RawMessage) (map[string]any, error) {
	var p struct {
		Height     int32          `json:"height"`
		Votes      voteField      `json:"header_votes"`
		Parameters parameterTable `json:"current_parameters"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	state := consensus.VotingState{Parameters: consensus.Parameters{Values: p.Parameters.Table}}
	_, err := state.Apply(n, &sigma.Header{Height: p.Height, Votes: p.Votes}, nil)
	if errors.Is(err, consensus.ErrMissingParameter) {
		return nil, err
	}
	return map[string]any{"valid": err == nil}, nil
}

func headerVotes(n *params.Network, raw json.RawMessage) (map[string]any, error) {
	var p struct {
		Votes voteField `json:"votes"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	// More votes are forbidden at the start of an epoch, which these entries leave out.
	const midEpoch = 1
	_, err := new(consensus.VotingState).Apply(n, &sigma.Header{Height: midEpoch, Votes: p.Votes}, nil)
	return map[string]any{"valid": err == nil}, nil
}

// number returns a value in the form that grading compares.
func number[T int32 | uint32](v T) json.Number { return json.Number(fmt.Sprint(v)) }
