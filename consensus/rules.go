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
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/blinklabs-io/ergo-node/codec"
)

// Rule identifies a validation rule. Miners can vote to disable some of them. The
// numbers are the reference node's.
type Rule int16

// The rules that the node checks. Rule 210 is that the parent is not invalid, but
// the reference node already treats such a parent as unknown.
const (
	RuleGenesisParent           Rule = 200
	RuleGenesisID               Rule = 201
	RuleGenesisHeight           Rule = 203
	RuleParent                  Rule = 204
	RuleTimestampOrder          Rule = 205
	RuleHeight                  Rule = 206
	RuleProofOfWork             Rule = 207
	RuleDifficulty              Rule = 208
	RuleTooOld                  Rule = 209
	RuleFutureTimestamp         Rule = 211
	RuleVotesNumber             Rule = 212
	RuleVotesDuplicates         Rule = 213
	RuleVotesContradictory      Rule = 214
	RuleVotesUnknown            Rule = 215
	RuleCheckpoint              Rule = 216
	RuleAlreadyApplied          Rule = 300
	RuleForkVote                Rule = 407
	RuleParseParameters         Rule = 408
	RuleMatchParameters         Rule = 409
	RuleBlockVersion            Rule = 410
	RuleParseValidationSettings Rule = 411
	RuleMatchValidationSettings Rule = 412
	RuleMatchParameters60       Rule = 414
	// Package state reports these two when it applies a block.
	RuleStateOperation Rule = 500
	RuleStateDigest    Rule = 501
)

// RuleError reports a violated rule.
type RuleError struct {
	Rule Rule
	Err  error
}

func (e *RuleError) Error() string { return fmt.Sprintf("rule %d: %v", e.Rule, e.Err) }

func (e *RuleError) Unwrap() error { return e.Err }

// Recoverable reports whether the data can become valid later. A peer that sends data
// that breaks any other rule misbehaves.
func (e *RuleError) Recoverable() bool {
	return e.Rule == RuleParent || e.Rule == RuleFutureTimestamp
}

func violation(rule Rule, format string, args ...any) error {
	return &RuleError{Rule: rule, Err: fmt.Errorf(format, args...)}
}

// mandatoryRules are the known rules that cannot be disabled. An update may name an
// unknown rule, which has no effect.
var mandatoryRules = []Rule{
	100, 101, 102, 103, 104, 105, 106, 107, 108, 109, 112, 113, 114, 115, 116, 117, 119, 122,
	200, 201, 203, 204, 205, 206, 207, 208, 209, 210, 211, 213, 214, 216,
	300, 301, 302, 303, 304, 305, 307, 403, 500, 501,
}

// RuleStatusCode says what an update does to a script rule.
type RuleStatusCode uint8

// The statuses of a script rule.
const (
	RuleEnabled  RuleStatusCode = 1
	RuleDisabled RuleStatusCode = 2
	RuleReplaced RuleStatusCode = 3
	RuleChanged  RuleStatusCode = 4
)

// ScriptRuleUpdate changes the status of a rule for scripts.
type ScriptRuleUpdate struct {
	Rule   Rule
	Status RuleStatusCode
	// NewRule belongs to RuleReplaced. It is zero if the update has a status that is
	// not known.
	NewRule Rule
	// Value belongs to RuleChanged.
	Value []byte
}

const firstScriptRule = 1000

// isScriptRule reports whether the status of a script rule can be changed.
func isScriptRule(r Rule) bool { return r >= firstScriptRule && r <= 1015 || r == 1019 }

// RuleUpdate is a change of the validation rules that miners vote on.
type RuleUpdate struct {
	Disabled []Rule
	Scripts  []ScriptRuleUpdate
}

// ReadRuleUpdate reads a change of the validation rules.
func ReadRuleUpdate(r *codec.Reader) (RuleUpdate, error) {
	var u RuleUpdate
	n, err := r.Uint32()
	if err != nil {
		return RuleUpdate{}, err
	}
	// The reference node takes counts as signed and reads nothing for a negative one.
	for range int32(n) { //nolint:gosec // see above
		id, err := r.Uint16()
		if err != nil {
			return RuleUpdate{}, err
		}
		u.Disabled = append(u.Disabled, Rule(id)) //nolint:gosec // wraps in the reference node
	}
	for _, rule := range u.Disabled {
		if slices.Contains(mandatoryRules, rule) {
			return RuleUpdate{}, fmt.Errorf("rule %d cannot be disabled", rule)
		}
	}
	if n, err = r.Uint32(); err != nil {
		return RuleUpdate{}, err
	}
	for range int32(n) { //nolint:gosec // see above
		s, err := readScriptRule(r)
		if err != nil {
			return RuleUpdate{}, err
		}
		u.Scripts = append(u.Scripts, s)
	}
	return u, nil
}

func readScriptRule(r *codec.Reader) (ScriptRuleUpdate, error) {
	id, err1 := readRuleOffset(r)
	size, err2 := r.Uint16()
	status, err3 := r.Byte()
	if err := errors.Join(err1, err2, err3); err != nil {
		return ScriptRuleUpdate{}, err
	}
	u := ScriptRuleUpdate{Rule: id, Status: RuleStatusCode(status)}
	var err error
	switch u.Status {
	case RuleEnabled, RuleDisabled:
	case RuleReplaced:
		u.NewRule, err = readRuleOffset(r)
	case RuleChanged:
		u.Value, err = r.Bytes(int(size))
	default:
		u.Status = RuleReplaced
		_, err = r.Bytes(int(size))
	}
	return u, err
}

func readRuleOffset(r *codec.Reader) (Rule, error) {
	offset, err := r.Uint16()
	return Rule(int32(offset) + firstScriptRule), err //nolint:gosec // wraps in the reference node
}

// Write writes a change of the validation rules.
func (u RuleUpdate) Write(w *codec.Writer) error {
	w.Uint64(uint64(len(u.Disabled)))
	for _, rule := range u.Disabled {
		if err := writeRule(w, int32(rule)); err != nil {
			return err
		}
	}
	w.Uint64(uint64(len(u.Scripts)))
	for _, s := range u.Scripts {
		if err := writeRule(w, int32(s.Rule)-firstScriptRule); err != nil {
			return err
		}
		var data codec.Writer
		switch s.Status {
		case RuleReplaced:
			if err := writeRule(&data, int32(s.NewRule)-firstScriptRule); err != nil {
				return err
			}
		case RuleChanged:
			if len(s.Value) > math.MaxUint16 {
				return fmt.Errorf("value of %d bytes for rule %d", len(s.Value), s.Rule)
			}
			data.Bytes(s.Value)
		case RuleEnabled, RuleDisabled:
		}
		w.Uint64(uint64(data.Len())) //nolint:gosec // a length
		w.Byte(byte(s.Status))
		w.Bytes(data.Result())
	}
	return nil
}

func writeRule(w *codec.Writer, id int32) error {
	if id < 0 {
		return fmt.Errorf("rule number %d is negative", id)
	}
	w.Uint64(uint64(id))
	return nil
}

func (u RuleUpdate) equal(v RuleUpdate) bool {
	return slices.Equal(u.Disabled, v.Disabled) &&
		slices.EqualFunc(u.Scripts, v.Scripts, func(a, b ScriptRuleUpdate) bool {
			return a.Rule == b.Rule && a.Status == b.Status && a.NewRule == b.NewRule && bytes.Equal(a.Value, b.Value)
		})
}

// Rules are the validation rules in force. The zero value has every rule active.
type Rules struct {
	// changes is everything that differs from the rules at genesis, in order.
	changes RuleUpdate
}

// Active reports whether a rule is checked.
func (r Rules) Active(rule Rule) bool {
	// The reference node does not list this rule, so disabling it does nothing.
	return rule == RuleMatchParameters60 || !slices.Contains(r.changes.Disabled, rule)
}

// ScriptRule returns the change to a script rule, if there is one.
func (r Rules) ScriptRule(rule Rule) (ScriptRuleUpdate, bool) {
	for _, s := range slices.Backward(r.changes.Scripts) {
		if s.Rule == rule {
			return s, true
		}
	}
	return ScriptRuleUpdate{}, false
}

// Changes returns everything that differs from the rules at genesis.
func (r Rules) Changes() RuleUpdate {
	return RuleUpdate{Disabled: slices.Clone(r.changes.Disabled), Scripts: slices.Clone(r.changes.Scripts)}
}

// updated applies a change.
func (r Rules) updated(u RuleUpdate) (Rules, error) {
	for _, s := range u.Scripts {
		if !isScriptRule(s.Rule) {
			return Rules{}, fmt.Errorf("unknown script rule %d", s.Rule)
		}
	}
	disabled := slices.Concat(r.changes.Disabled, u.Disabled)
	slices.Sort(disabled)
	scripts := slices.DeleteFunc(slices.Clone(r.changes.Scripts), func(s ScriptRuleUpdate) bool {
		return slices.ContainsFunc(u.Scripts, func(t ScriptRuleUpdate) bool { return s.Rule == t.Rule })
	})
	scripts = append(scripts, u.Scripts...)
	slices.SortStableFunc(scripts, func(a, b ScriptRuleUpdate) int { return cmp.Compare(a.Rule, b.Rule) })
	return Rules{RuleUpdate{Disabled: slices.Compact(disabled), Scripts: scripts}}, nil
}
