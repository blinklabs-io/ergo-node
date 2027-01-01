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
	"encoding/binary"
	"hash/fnv"
	"math/big"
	"math/rand/v2"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// prover makes proofs for tests. Its random numbers follow from a name, so anyone can
// calculate its secrets.
type prover struct{ random *rand.ChaCha8 }

func newProver(name string) *prover {
	h := fnv.New64a()
	h.Write([]byte(name))
	var seed [32]byte
	binary.BigEndian.PutUint64(seed[:], h.Sum64())
	return &prover{rand.NewChaCha8(seed)}
}

func (p *prover) bytes(n int) []byte {
	b := make([]byte, n)
	_, _ = p.random.Read(b)
	return b
}

func (p *prover) scalar() *big.Int {
	n := new(big.Int).SetBytes(p.bytes(32))
	return n.Mod(n, crypto.GroupOrder())
}

func (p *prover) challenge() challenge { return challenge(p.bytes(challengeSize)) }

// step is a node of a proof. A simulated one has a challenge before the root does.
type step struct {
	proposition Proposition
	secret      *big.Int
	simulated   bool
	children    []*step

	challenge       challenge
	nonce, response *big.Int
	commitments     []crypto.Point
	polynomial      polynomial
}

// plan decides which steps of a proof are simulated: those with too few secrets, and
// those that a connective does not need.
func (p *prover) plan(proposition Proposition, secrets map[Proposition]*big.Int) *step {
	s := &step{proposition: proposition}
	var children []Proposition
	needed := 0
	switch q := proposition.(type) {
	case ProveDlog, ProveDHTuple:
		s.secret = secrets[proposition]
		s.simulated = s.secret == nil
		return s
	case And:
		children, needed = q.Children, len(q.Children)
	case Or:
		children, needed = q.Children, 1
	case Threshold:
		children, needed = q.Children, q.K
	}
	for _, child := range children {
		c := p.plan(child, secrets)
		if !c.simulated && needed > 0 {
			needed--
		} else {
			c.simulate()
		}
		s.children = append(s.children, c)
	}
	if needed > 0 {
		s.simulate()
	}
	return s
}

func (s *step) simulate() {
	s.simulated = true
	for _, c := range s.children {
		c.simulate()
	}
}

// bases returns the pairs of base and public value of a leaf.
func bases(p Proposition) [][2]crypto.Point {
	switch p := p.(type) {
	case ProveDlog:
		return [][2]crypto.Point{{crypto.Generator(), p.Value}}
	case ProveDHTuple:
		return [][2]crypto.Point{{p.G, p.U}, {p.H, p.V}}
	default:
		return nil
	}
}

// commit chooses everything that does not depend on the challenge of the root.
func (p *prover) commit(s *step) {
	if pairs := bases(s.proposition); pairs != nil {
		if s.simulated {
			s.response = p.scalar()
		} else {
			s.nonce = p.scalar()
		}
		for _, b := range pairs {
			if s.simulated {
				e := new(big.Int).SetBytes(s.challenge[:])
				s.commitments = append(s.commitments, commitment(b[0], b[1], s.response, e))
			} else {
				s.commitments = append(s.commitments, b[0].Exponentiate(s.nonce))
			}
		}
		return
	}
	for _, c := range s.children {
		if c.simulated {
			c.challenge = p.challenge()
		}
	}
	if s.simulated {
		if t, ok := s.proposition.(Threshold); ok {
			s.polynomial = polynomial{crypto.DecodeField192(s.challenge)}
			for range len(t.Children) - t.K {
				s.polynomial = append(s.polynomial, crypto.DecodeField192(p.challenge()))
			}
		}
		s.divide()
	}
	for _, c := range s.children {
		p.commit(c)
	}
}

// divide sets the challenges of the children that follow from the others.
func (s *step) divide() {
	switch s.proposition.(type) {
	case And:
		for _, c := range s.children {
			c.challenge = s.challenge
		}
	case Or:
		if len(s.children) == 0 {
			return
		}
		// Any child can be the one that follows if all are simulated.
		free := s.children[len(s.children)-1]
		for _, c := range s.children {
			if !c.simulated {
				free = c
			}
		}
		rest := s.challenge
		for _, c := range s.children {
			if c != free {
				for i := range rest {
					rest[i] ^= c.challenge[i]
				}
			}
		}
		free.challenge = rest
	case Threshold:
		if s.polynomial == nil {
			xs, ys := []int{0}, []crypto.Field192{crypto.DecodeField192(s.challenge)}
			for i, c := range s.children {
				if c.simulated {
					xs, ys = append(xs, i+1), append(ys, crypto.DecodeField192(c.challenge))
				}
			}
			s.polynomial = interpolatePolynomial(xs, ys)
		}
		for i, c := range s.children {
			c.challenge = s.polynomial.at(i + 1).Encode()
		}
	}
}

// interpolatePolynomial returns the polynomial through points with different x.
func interpolatePolynomial(xs []int, ys []crypto.Field192) polynomial {
	sum := make(polynomial, len(xs))
	for i, y := range ys {
		// The product of (x - other) / (own - other). Subtraction is addition.
		term := polynomial{y}
		for j, other := range xs {
			if i == j {
				continue
			}
			o := crypto.Field192{uint64(other)}                     //nolint:gosec // small
			scale := crypto.Field192{uint64(xs[i])}.Add(o).Invert() //nolint:gosec // small
			next := make(polynomial, len(term)+1)
			for k, c := range term {
				c = c.Multiply(scale)
				next[k] = next[k].Add(c.Multiply(o))
				next[k+1] = next[k+1].Add(c)
			}
			term = next
		}
		for k, c := range term {
			sum[k] = sum[k].Add(c)
		}
	}
	return sum
}

func (s *step) transcript(b []byte) []byte {
	if s.commitments != nil {
		return appendLeaf(b, s.proposition, s.commitments...)
	}
	b = appendConnective(b, s.proposition, len(s.children))
	for _, c := range s.children {
		b = c.transcript(b)
	}
	return b
}

func (s *step) respond() {
	if s.nonce != nil {
		z := new(big.Int).SetBytes(s.challenge[:])
		z.Mul(z, s.secret).Add(z, s.nonce)
		s.response = z.Mod(z, crypto.GroupOrder())
	}
	if !s.simulated {
		s.divide()
	}
	for _, c := range s.children {
		c.respond()
	}
}

func (s *step) encode(b []byte, withChallenge bool) []byte {
	if withChallenge {
		b = append(b, s.challenge[:]...)
	}
	if s.response != nil {
		return append(b, s.response.FillBytes(make([]byte, responseSize))...)
	}
	if s.polynomial != nil {
		for _, c := range s.polynomial[1:] {
			e := c.Encode()
			b = append(b, e[:]...)
		}
	}
	_, or := s.proposition.(Or)
	for i, c := range s.children {
		b = c.encode(b, or && i < len(s.children)-1)
	}
	return b
}

// prove returns a proof, which is only valid if secrets are enough for one.
func (p *prover) prove(proposition Proposition, secrets map[Proposition]*big.Int, message []byte) []byte {
	root := p.plan(proposition, secrets)
	if root.simulated {
		root.challenge = p.challenge()
	}
	p.commit(root)
	if !root.simulated {
		root.challenge = challengeOf(root.transcript(nil), message)
	}
	root.respond()
	return root.encode(nil, true)
}
