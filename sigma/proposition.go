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

package sigma

import (
	"math"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// Codes of the kinds of proposition. The first three are shared with operations.
const (
	codeAnd          = 150
	codeOr           = 151
	codeAtLeast      = 152
	codeProveDlog    = 205
	codeProveDHT     = 206
	codeTrivialFalse = 210
	codeTrivialTrue  = 211
)

// maxThresholdChildren is a limit of the polynomial arithmetic that proves a
// threshold.
const maxThresholdChildren = 255

// maxPropositionSize is the size that the children of a proposition may not reach.
const maxPropositionSize = 1024

// Proposition is a statement that a spender proves: a TrivialProp, ProveDlog,
// ProveDHTuple, And, Or or Threshold.
type Proposition interface{ propositionCode() byte }

// TrivialProp needs no proof. It is either true or false.
type TrivialProp bool

// ProveDlog states knowledge of the discrete logarithm of Value.
type ProveDlog struct{ Value crypto.Point }

// ProveDHTuple states that G, H, U and V form a Diffie-Hellman tuple whose secret
// exponent is known.
type ProveDHTuple struct{ G, H, U, V crypto.Point }

// And is true when all of its children are.
type And struct{ Children []Proposition }

// Or is true when any of its children is.
type Or struct{ Children []Proposition }

// Threshold is true when at least K of its children are.
type Threshold struct {
	K        int
	Children []Proposition
}

func (p TrivialProp) propositionCode() byte {
	if p {
		return codeTrivialTrue
	}
	return codeTrivialFalse
}

func (ProveDlog) propositionCode() byte    { return codeProveDlog }
func (ProveDHTuple) propositionCode() byte { return codeProveDHT }
func (And) propositionCode() byte          { return codeAnd }
func (Or) propositionCode() byte           { return codeOr }
func (Threshold) propositionCode() byte    { return codeAtLeast }

// Proposition reads a proposition.
func (r *Reader) Proposition() (Proposition, error) {
	if err := r.descend(); err != nil {
		return nil, err
	}
	p, err := r.proposition()
	if err != nil {
		return nil, err
	}
	r.ascend()
	return p, nil
}

func (r *Reader) proposition() (Proposition, error) {
	c, err := r.Byte()
	if err != nil {
		return nil, err
	}
	switch c {
	case codeTrivialFalse:
		return TrivialProp(false), nil
	case codeTrivialTrue:
		return TrivialProp(true), nil
	case codeProveDlog:
		value, err := crypto.ReadPoint(r.Reader)
		return ProveDlog{value}, err
	case codeProveDHT:
		var points [4]crypto.Point
		for i := range points {
			if points[i], err = crypto.ReadPoint(r.Reader); err != nil {
				return nil, err
			}
		}
		return ProveDHTuple{G: points[0], H: points[1], U: points[2], V: points[3]}, nil
	case codeAnd:
		children, err := r.propositions()
		return And{children}, err
	case codeOr:
		children, err := r.propositions()
		return Or{children}, err
	case codeAtLeast:
		k, err := r.Uint16()
		if err != nil {
			return nil, err
		}
		children, err := r.propositions()
		if err != nil {
			return nil, err
		}
		if int(k) > len(children) || len(children) > maxThresholdChildren {
			return nil, malformed("threshold %d of %d", k, len(children))
		}
		return Threshold{K: int(k), Children: children}, nil
	default:
		return nil, malformed("proposition code %d", c)
	}
}

func (r *Reader) propositions() ([]Proposition, error) {
	n, err := r.Uint16()
	if err != nil {
		return nil, err
	}
	children := make([]Proposition, 0, min(int(n), initialCapacity))
	for range n {
		child, err := r.Proposition()
		if err != nil {
			return nil, err
		}
		children = append(children, child)
	}
	if size := totalSize(children); size >= maxPropositionSize {
		return nil, malformed("propositions of size %d", size)
	}
	return children, nil
}

// propositionSize counts the curve points and connectives of a proposition.
func propositionSize(p Proposition) int {
	switch p := p.(type) {
	case ProveDHTuple:
		return 4
	case And:
		return 1 + totalSize(p.Children)
	case Or:
		return 1 + totalSize(p.Children)
	case Threshold:
		return 1 + totalSize(p.Children)
	default:
		return 1
	}
}

func totalSize(children []Proposition) int {
	size := 0
	for _, child := range children {
		size += propositionSize(child)
	}
	return size
}

// Proposition writes a proposition.
func (w *Writer) Proposition(p Proposition) error {
	w.Byte(p.propositionCode())
	switch p := p.(type) {
	case TrivialProp:
		return nil
	case ProveDlog:
		w.point(p.Value)
		return nil
	case ProveDHTuple:
		w.point(p.G)
		w.point(p.H)
		w.point(p.U)
		w.point(p.V)
		return nil
	case And:
		return w.propositions(p.Children)
	case Or:
		return w.propositions(p.Children)
	case Threshold:
		if p.K < 0 || p.K > len(p.Children) || len(p.Children) > maxThresholdChildren {
			return malformed("threshold %d of %d", p.K, len(p.Children))
		}
		w.count(p.K)
		return w.propositions(p.Children)
	default:
		return malformed("unknown proposition %v", p)
	}
}

func (w *Writer) propositions(children []Proposition) error {
	if len(children) > math.MaxUint16 {
		return malformed("%d propositions", len(children))
	}
	w.count(len(children))
	for _, child := range children {
		if err := w.Proposition(child); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) point(p crypto.Point) {
	encoded := p.Encode()
	w.Bytes(encoded[:])
}
