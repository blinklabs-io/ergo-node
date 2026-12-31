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
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// ParameterID identifies a voted parameter. A vote for the negated identifier is a
// vote to decrease it.
type ParameterID int8

// The voted parameters, followed by the state of a soft-fork vote.
const (
	StorageFeeFactor  ParameterID = 1
	MinValuePerByte   ParameterID = 2
	MaxBlockSize      ParameterID = 3
	MaxBlockCost      ParameterID = 4
	TokenAccessCost   ParameterID = 5
	InputCost         ParameterID = 6
	DataInputCost     ParameterID = 7
	OutputCost        ParameterID = 8
	SubblocksPerBlock ParameterID = 9

	SoftFork               ParameterID = 120
	SoftForkVotes          ParameterID = 121
	SoftForkStartingHeight ParameterID = 122
	BlockVersion           ParameterID = 123

	ruleUpdateField = 124
)

const (
	parametersPrefix = 0
	rulesPrefix      = 2

	maxParameterVotes = 2

	defaultSubblocksPerBlock = 30

	interpreter60Version = 4
)

// Parameters are the values that miners vote on.
type Parameters struct {
	// Height is the first block of the voting epoch, or zero before the first one.
	Height int32
	Values map[ParameterID]int32
	// Proposed is the change of the rules that a soft-fork vote is about.
	Proposed RuleUpdate
}

// ErrMissingParameter reports parameters without a value that a rule needs.
var ErrMissingParameter = errors.New("parameter is not set")

func (p Parameters) value(id ParameterID) (int32, error) {
	v, ok := p.Values[id]
	if !ok {
		return 0, fmt.Errorf("%w: %d", ErrMissingParameter, id)
	}
	return v, nil
}

// limits of a parameter. Step zero means one percent of the current value.
type limits struct{ lowest, highest, step int32 }

const noLimit = 1<<30 - 1

var parameterLimits = map[ParameterID]limits{
	StorageFeeFactor:  {0, 2_500_000, 25_000},
	MinValuePerByte:   {0, 10_000, 10},
	MaxBlockSize:      {16 * 1024, noLimit, 0},
	MaxBlockCost:      {16 * 1024, noLimit, 0},
	SubblocksPerBlock: {2, 2048, 1},
}

// VoteCount is the number of votes for a parameter in the current epoch.
type VoteCount struct {
	ID    ParameterID
	Votes int32
}

// Tally counts what the first block of an epoch voted for. Other votes have no effect.
// The order matters if a parameter is voted up and down.
type Tally []VoteCount

// NewTally starts the count for an epoch with the votes in its first header.
func NewTally(votes [3]byte) Tally {
	ids := castVotes(votes)
	t := make(Tally, len(ids))
	for i, id := range ids {
		t[i] = VoteCount{id, 1}
	}
	return t
}

// Add returns the count with the votes in a later header of the epoch.
func (t Tally) Add(votes [3]byte) Tally {
	t = slices.Clone(t)
	for _, id := range castVotes(votes) {
		for i := range t {
			if t[i].ID == id {
				t[i].Votes++
			}
		}
	}
	return t
}

// VotingState is what the blocks up to some height have decided by voting.
type VotingState struct {
	Parameters Parameters
	Rules      Rules
	Votes      Tally
}

// NewVotingState returns the state before the first block.
func NewVotingState(n *params.Network) *VotingState {
	proposed := RuleUpdate{}
	for _, rule := range n.Voting.InitialDisabledRules {
		proposed.Disabled = append(proposed.Disabled, Rule(rule)) //nolint:gosec // small
	}
	return &VotingState{Parameters: Parameters{
		Values: map[ParameterID]int32{
			StorageFeeFactor: 1_250_000,
			MinValuePerByte:  360,
			MaxBlockSize:     512 * 1024,
			MaxBlockCost:     1_000_000,
			TokenAccessCost:  100,
			InputCost:        2_000,
			DataInputCost:    100,
			OutputCost:       100,
			BlockVersion:     int32(n.Voting.InitialBlockVersion),
		},
		Proposed: proposed,
	}}
}

// Apply returns the state after a block. The state itself does not change.
// Extension is nil if only headers are processed, which leaves the parameters as they
// are.
func (s *VotingState) Apply(n *params.Network, h *sigma.Header, extension *ledger.Extension) (*VotingState, error) {
	epochStarts := h.Height > 0 && h.Height%int32(n.Voting.EpochLength) == 0 //nolint:gosec // small
	if err := s.Rules.checkVotes(h.Votes, epochStarts); err != nil {
		return nil, err
	}
	votes := castVotes(h.Votes)
	if err := s.checkForkVote(n.Voting, h.Height, votes); err != nil {
		return nil, err
	}
	if !epochStarts || extension == nil {
		return &VotingState{s.Parameters, s.Rules, s.Votes.Add(h.Votes)}, nil
	}
	next := &VotingState{Votes: NewTally(h.Votes)}
	var err error
	next.Parameters, next.Rules, err = s.startEpoch(n, h, extension, slices.Contains(votes, SoftFork))
	if err != nil {
		return nil, err
	}
	return next, nil
}

// castVotes returns the votes of a header without the empty ones.
func castVotes(field [3]byte) []ParameterID {
	var votes []ParameterID
	for _, b := range field {
		if b != 0 {
			votes = append(votes, ParameterID(b)) //nolint:gosec // signed in the reference node
		}
	}
	return votes
}

func (r Rules) checkVotes(field [3]byte, epochStarts bool) error {
	votes := castVotes(field)
	n := 0
	for _, id := range votes {
		if id != SoftFork {
			n++
		}
	}
	if n > maxParameterVotes && r.Active(RuleVotesNumber) {
		return violation(RuleVotesNumber, "%d votes for parameters", n)
	}
	for i, id := range votes {
		if slices.Contains(votes[i+1:], id) {
			return violation(RuleVotesDuplicates, "two votes for %d", id)
		}
		// The lowest identifier is its own opposite.
		if slices.Contains(votes, -id) {
			return violation(RuleVotesContradictory, "votes for %d and its opposite", id)
		}
		// Later parameters and decreases are not in the reference node's list either.
		known := id >= StorageFeeFactor && id <= OutputCost || id == SoftFork
		if epochStarts && !known && r.Active(RuleVotesUnknown) {
			return violation(RuleVotesUnknown, "vote for %d", id)
		}
	}
	return nil
}

// checkForkVote rejects votes for a soft-fork after its vote has ended and until its
// activation is complete.
func (s *VotingState) checkForkVote(v params.Voting, height int32, votes []ParameterID) error {
	start, voting := s.Parameters.Values[SoftForkStartingHeight]
	if !voting || !slices.Contains(votes, SoftFork) || !s.Rules.Active(RuleForkVote) {
		return nil
	}
	collected, err := s.Parameters.value(SoftForkVotes)
	if err != nil {
		return &RuleError{RuleForkVote, err}
	}
	p := newForkPeriods(v, start)
	end := p.rejected
	if p.approved(collected) {
		end = p.complete
	}
	if height >= p.votingEnds && height < end {
		return violation(RuleForkVote, "no vote for a soft-fork is possible at height %d", height)
	}
	return nil
}

// forkPeriods are the heights where a soft-fork vote changes state. Arithmetic is
// 32-bit as in the reference node.
type forkPeriods struct {
	votingEnds, rejected, activation, complete int32
	threshold                                  int32
}

func newForkPeriods(v params.Voting, start int32) forkPeriods {
	epoch, voting, activation := int32(v.EpochLength), int32(v.SoftForkEpochs), int32(v.ActivationEpochs) //nolint:gosec // small
	return forkPeriods{
		votingEnds: start + epoch*voting,
		rejected:   start + epoch*(voting+1),
		activation: start + epoch*(voting+activation),
		complete:   start + epoch*(voting+activation+1),
		threshold:  epoch * voting * 9 / 10,
	}
}

func (p forkPeriods) approved(votes int32) bool { return votes > p.threshold }

// startEpoch checks the parameters and rules that the first block of an epoch states
// and returns them.
func (s *VotingState) startEpoch(
	n *params.Network, h *sigma.Header, extension *ledger.Extension, forkVote bool,
) (Parameters, Rules, error) {
	fail := func(err error) (Parameters, Rules, error) { return Parameters{}, Rules{}, err }
	stated, err := parseParameters(h.Height, extension)
	if err != nil {
		return fail(&RuleError{RuleParseParameters, err})
	}
	statedRules, err := parseRules(extension)
	if err != nil {
		return fail(&RuleError{RuleParseValidationSettings, err})
	}
	computed, rules := stated, statedRules
	// The first epoch states the initial parameters.
	if s.Parameters.Height != 0 {
		var activated RuleUpdate
		computed, activated, err = s.Parameters.Next(n, h.Height, forkVote, s.Votes, stated.Proposed)
		if err != nil {
			return fail(err)
		}
		if rules, err = s.Rules.updated(activated); err != nil {
			return fail(err)
		}
	}
	if _, ok := computed.Values[SubblocksPerBlock]; !ok &&
		h.Version >= interpreter60Version && !s.Rules.Active(RuleMatchParameters) {
		value, ok := stated.Values[SubblocksPerBlock]
		if !ok {
			value = defaultSubblocksPerBlock
		}
		computed.Values = maps.Clone(computed.Values)
		computed.Values[SubblocksPerBlock] = value
	}
	if s.Rules.Active(RuleBlockVersion) {
		version, err := computed.value(BlockVersion)
		if err != nil {
			return fail(&RuleError{RuleBlockVersion, err})
		}
		if int8(version) != h.Version { //nolint:gosec // wraps in the reference node
			return fail(violation(RuleBlockVersion, "block version %d instead of %d", h.Version, version))
		}
	}
	if s.Rules.Active(RuleMatchParameters) {
		if len(stated.Values) != len(computed.Values) {
			return fail(violation(RuleMatchParameters, "%d parameters instead of %d",
				len(stated.Values), len(computed.Values)))
		}
		if err := stated.match(computed); err != nil {
			return fail(&RuleError{RuleMatchParameters, err})
		}
	}
	// Parameters may be missing from what the block states, but not added.
	if h.Version >= interpreter60Version {
		if err := stated.match(computed); err != nil {
			return fail(&RuleError{RuleMatchParameters60, err})
		}
	}
	if s.Rules.Active(RuleMatchValidationSettings) && !statedRules.changes.equal(rules.changes) {
		return fail(violation(RuleMatchValidationSettings, "unexpected validation rules"))
	}
	return stated, statedRules, nil
}

// match checks that every value is also in q.
func (p Parameters) match(q Parameters) error {
	for id, v := range p.Values {
		if want, ok := q.Values[id]; !ok || v != want {
			return fmt.Errorf("parameter %d is %d instead of %d", id, v, want)
		}
	}
	return nil
}

// parseParameters reads the parameters in the extension of a block.
func parseParameters(height int32, extension *ledger.Extension) (Parameters, error) {
	p := Parameters{Height: height, Values: map[ParameterID]int32{}}
	proposed := false
	for _, f := range extension.Fields {
		if f.Key[0] != parametersPrefix {
			continue
		}
		if f.Key[1] == ruleUpdateField {
			if !proposed {
				proposed = true
				// As in the reference node, one that cannot be read proposes nothing.
				if u, err := ReadRuleUpdate(codec.NewReader(f.Value)); err == nil {
					p.Proposed = u
				}
			}
			continue
		}
		if len(f.Value) != 4 {
			return Parameters{}, fmt.Errorf("parameter %d has %d bytes", f.Key[1], len(f.Value))
		}
		//nolint:gosec // signed in the reference node
		p.Values[ParameterID(f.Key[1])] = int32(binary.BigEndian.Uint32(f.Value))
	}
	if len(p.Values) == 0 {
		return Parameters{}, errors.New("no parameters")
	}
	return p, nil
}

// parseRules reads the validation rules in the extension of a block. They are
// everything that differs from the rules at genesis.
func parseRules(extension *ledger.Extension) (Rules, error) {
	var parts []ledger.ExtensionField
	for _, f := range extension.Fields {
		if f.Key[0] == rulesPrefix {
			parts = append(parts, f)
		}
	}
	if len(parts) == 0 {
		return Rules{}, nil
	}
	slices.SortStableFunc(parts, func(a, b ledger.ExtensionField) int {
		return int(int8(a.Key[1])) - int(int8(b.Key[1])) //nolint:gosec // signed in the reference node
	})
	var data []byte
	for _, f := range parts {
		data = append(data, f.Value...)
	}
	u, err := ReadRuleUpdate(codec.NewReader(data))
	if err != nil {
		return Rules{}, err
	}
	return Rules{}.updated(u)
}

// Next returns the parameters of the epoch that starts at a height and the change of
// the rules that takes effect with it. Votes are those of the epoch before.
func (p Parameters) Next(
	n *params.Network, height int32, forkVote bool, votes Tally, proposed RuleUpdate,
) (Parameters, RuleUpdate, error) {
	fail := func(err error) (Parameters, RuleUpdate, error) { return Parameters{}, RuleUpdate{}, err }
	values, activated, err := p.nextFork(n, height, forkVote, votes)
	if err != nil {
		return fail(err)
	}
	if err := p.applyVotes(n.Voting, votes, values); err != nil {
		return fail(err)
	}
	update := RuleUpdate{}
	if activated {
		update = proposed
	}
	if _, ok := values[SubblocksPerBlock]; !ok && values[BlockVersion] == interpreter60Version &&
		!slices.Contains(update.Disabled, RuleMatchParameters) {
		values[SubblocksPerBlock] = defaultSubblocksPerBlock
	}
	return Parameters{Height: height, Values: values, Proposed: proposed}, update, nil
}

// nextFork advances the vote for a soft-fork and reports whether the fork activates.
// Every condition is about the values before the epoch, not about the changes that it
// makes itself.
func (p Parameters) nextFork(
	n *params.Network, height int32, forkVote bool, epochVotes Tally,
) (map[ParameterID]int32, bool, error) {
	values := make(map[ParameterID]int32, len(p.Values))
	maps.Copy(values, p.Values)
	restart := func() {
		values[SoftForkStartingHeight] = height
		values[SoftForkVotes] = 0
	}
	activated := false
	start, voting := p.Values[SoftForkStartingHeight]
	periods := newForkPeriods(n.Voting, start)
	switch {
	case !voting:
		if forkVote && height%int32(n.Voting.EpochLength) == 0 { //nolint:gosec // small
			restart()
		}
	case height <= periods.votingEnds || height == periods.rejected ||
		height == periods.activation || height == periods.complete:
		// The reference node also reads the count only at these heights.
		votes, err := p.value(SoftForkVotes)
		if err != nil {
			return nil, false, err
		}
		for _, c := range epochVotes {
			if c.ID == SoftFork {
				votes += c.Votes
				break
			}
		}
		approved := periods.approved(votes)
		if height == periods.complete && approved || height == periods.rejected && !approved {
			delete(values, SoftForkStartingHeight)
			delete(values, SoftForkVotes)
		}
		if forkVote && (height == periods.complete || height == periods.rejected && !approved) {
			restart()
		}
		if height <= periods.votingEnds {
			values[SoftForkVotes] = votes
		}
		if height == periods.activation && approved {
			version, ok := values[BlockVersion]
			if !ok {
				return nil, false, errors.New("block version is not set")
			}
			values[BlockVersion] = version + 1
			activated = true
		}
	}
	// Version 2 was not voted on.
	if int64(height) == int64(n.Version2.ActivationHeight) {
		version, ok := values[BlockVersion]
		if !ok {
			return nil, false, errors.New("block version is not set")
		}
		if version == 1 {
			values[BlockVersion] = 2
		}
	}
	return values, activated, nil
}

// applyVotes changes the values that more than half of the epoch voted for. Each step
// starts from the value before the epoch, so the last of several wins.
func (p Parameters) applyVotes(v params.Voting, votes Tally, values map[ParameterID]int32) error {
	for _, c := range votes {
		if c.ID >= SoftFork || c.Votes <= int32(v.EpochLength)/2 { //nolint:gosec // small
			continue
		}
		id := max(c.ID, -c.ID)
		current, err := p.value(id)
		if err != nil {
			return err
		}
		l, ok := parameterLimits[id]
		if !ok {
			l = limits{0, noLimit, 0}
		}
		step := l.step
		if step == 0 {
			step = max(1, current/100)
		}
		switch {
		case c.ID > 0 && current < l.highest:
			current += step
		case c.ID < 0 && current > l.lowest:
			current -= step
		}
		values[id] = current
	}
	return nil
}
