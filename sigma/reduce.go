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

// allOf returns a proposition that is true when all of its children are.
func allOf(children []Proposition) (Proposition, error) {
	return connect(children, false, func(rest []Proposition) Proposition { return And{rest} })
}

// anyOf returns a proposition that is true when any of its children is.
func anyOf(children []Proposition) (Proposition, error) {
	return connect(children, true, func(rest []Proposition) Proposition { return Or{rest} })
}

// connect combines propositions. One trivial proposition decides the result, and the
// other has no effect on it.
func connect(children []Proposition, decisive TrivialProp, combine func([]Proposition) Proposition) (Proposition, error) {
	if len(children) == 0 {
		return nil, malformed("connective without children")
	}
	var rest []Proposition
	for _, child := range children {
		switch child {
		case decisive:
			return decisive, nil
		case !decisive:
		default:
			rest = append(rest, child)
		}
	}
	switch len(rest) {
	case 0:
		return !decisive, nil
	case 1:
		return rest[0], nil
	}
	return checkProposition(combine(rest))
}

// atLeast returns a proposition that is true when a number of its children are.
func atLeast(bound int, children []Proposition) (Proposition, error) {
	if len(children) > maxThresholdChildren {
		return nil, malformed("threshold of %d children", len(children))
	}
	if bound <= 0 {
		return TrivialProp(true), nil
	}
	if bound > len(children) {
		return TrivialProp(false), nil
	}
	var rest []Proposition
	left := len(children)
	for i, child := range children {
		if bound == 1 {
			return anyOf(append(rest, children[i:]...))
		}
		if bound == left {
			return allOf(append(rest, children[i:]...))
		}
		switch child {
		case TrivialProp(true):
			left--
			bound--
		case TrivialProp(false):
			left--
		default:
			rest = append(rest, child)
		}
	}
	if bound == 1 {
		return anyOf(rest)
	}
	if bound == left {
		return allOf(rest)
	}
	return checkProposition(Threshold{K: bound, Children: rest})
}

// checkProposition fails if a proposition that a script builds is too large.
func checkProposition(p Proposition) (Proposition, error) {
	if propositionDepth(p) > MaxTreeDepth {
		return nil, ErrDepth
	}
	if propositionSize(p)-1 >= maxPropositionSize {
		return nil, malformed("proposition of size %d", propositionSize(p))
	}
	return p, nil
}

func propositionDepth(p Proposition) int {
	var children []Proposition
	switch p := p.(type) {
	case And:
		children = p.Children
	case Or:
		children = p.Children
	case Threshold:
		children = p.Children
	}
	depth := 0
	for _, child := range children {
		depth = max(depth, propositionDepth(child))
	}
	return depth + 1
}
