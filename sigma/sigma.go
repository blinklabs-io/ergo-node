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

// Package sigma implements the types, values and scripts of the Ergo contract
// language.
//
// Boxes and headers are defined here, because a script constant can hold one.
package sigma

import (
	"errors"
	"fmt"

	"github.com/blinklabs-io/ergo-node/codec"
)

const (
	// MaxTreeDepth is the deepest nesting of values that can be read.
	MaxTreeDepth = 110
	// MaxTypeDepth is the deepest nesting of a type that can be read.
	MaxTypeDepth = 8
	// maxConstructedTypeDepth and maxTypeSize limit every type that reading a
	// script computes. The size is the number of types in it, itself included.
	maxConstructedTypeDepth = 10
	maxTypeSize             = 128

	// initialCapacity bounds the memory set aside for a list before its items are
	// read. Lists nest, so the bytes left are not a bound for all of them together.
	initialCapacity = 16

	scriptV5 = 2 // introduced by protocol version 5.0
	scriptV6 = 3 // introduced by protocol version 6.0
)

// Version is the context that decides which types, operations and methods exist.
type Version struct {
	// Activated is the script version that miners have activated, which is the
	// block version minus one.
	Activated byte
	// Tree is the version in the header of the script being read. Data outside a
	// script uses the activated version.
	Tree byte
}

func (v Version) v6Activated() bool { return v.Activated >= scriptV6 }

func (v Version) v3Tree() bool { return v.Tree >= scriptV6 }

// Identifiers of the reference node's validation rules.
const (
	ruleRootIsSigmaProp   = 1001
	ruleOpcode            = 1002
	rulePrimitiveType     = 1007
	ruleType              = 1008
	ruleSerializableType  = 1009
	ruleTypeWithMethods   = 1010
	ruleMethod            = 1011
	ruleSizeBit           = 1012
	rulePositionLimit     = 1014
	ruleMethodV6          = 1016
	rulePrimitiveTypeV6   = 1017
	ruleTypeV6            = 1018
	ruleRegisterType      = 1019
	ruleZeroWidthElements = 1020
)

// RuleError reports a violation of a rule that a soft fork can change. A script
// that declares its size and violates such a rule is kept unparsed; any other
// error makes the script invalid.
type RuleError struct {
	Rule int
	Err  error
}

func (e *RuleError) Error() string { return fmt.Sprintf("rule %d: %v", e.Rule, e.Err) }

func (e *RuleError) Unwrap() error { return e.Err }

func ruleErrorf(rule int, format string, args ...any) error {
	return &RuleError{Rule: rule, Err: fmt.Errorf(format, args...)}
}

// violatedRule returns the rule that an error violates.
func violatedRule(err error) (int, bool) {
	if rule, ok := errors.AsType[*RuleError](err); ok {
		return rule.Rule, true
	}
	return rulePositionLimit, errors.Is(err, codec.ErrLimit)
}

var (
	// ErrDepth reports nesting beyond MaxTreeDepth or MaxTypeDepth.
	ErrDepth = errors.New("nested too deeply")
	// ErrMalformed reports bytes or values that do not form a valid object.
	ErrMalformed = errors.New("malformed")
)

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// Reader reads types, values and scripts.
type Reader struct {
	*codec.Reader
	version Version
	level   int
	// constants are the segregated constants of the script being read.
	constants []Constant
	// definitions holds the types of definitions and parameters by identifier. The
	// reference node never removes one, not even at the end of a script.
	definitions map[int32]Type
	// deserializes is set once the script contains an operation that runs a script
	// from the context or a register.
	deserializes bool
}

// NewReader returns a reader of data. What it returns shares memory with data,
// which must not change.
func NewReader(data []byte, version Version) *Reader {
	return ContinueReader(codec.NewReader(data), version)
}

// ContinueReader returns a reader that starts at the position of r and moves it.
func ContinueReader(r *codec.Reader, version Version) *Reader {
	return &Reader{Reader: r, version: version, definitions: map[int32]Type{}}
}

// Version returns the version that the reader was made for.
func (r *Reader) Version() Version { return r.version }

// descend enters a nested value. Every successful read calls ascend. A failed one
// does not, so the level stays raised when the failure is a script that is then
// kept unparsed. The reference node counts the same way.
func (r *Reader) descend() error {
	if r.level+1 > MaxTreeDepth {
		return fmt.Errorf("%w: value at depth %d", ErrDepth, r.level+1)
	}
	r.level++
	return nil
}

func (r *Reader) ascend() { r.level-- }

// Writer writes types, values and scripts.
type Writer struct {
	codec.Writer
	version Version
}

// NewWriter returns an empty writer.
func NewWriter(version Version) *Writer { return &Writer{version: version} }
