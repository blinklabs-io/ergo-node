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
	"math/big"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// challengeSize is the length of a challenge. Challenges are elements of the field that
// the polynomial of a threshold is over.
const challengeSize = crypto.Field192Size

// responseSize is the length of the response to the challenge of a leaf.
const responseSize = 32

// Costs of a verification, in tenths of a unit of block cost.
const (
	costVerifyDlog       = 10 + 3400 + 570
	costVerifyDHTuple    = 10 + 6450 + 680
	costVerifyConnective = 15

	costParsePolynomial      = 10
	costParseCoefficient     = 10
	costEvaluatePolynomial   = 3
	costEvaluateCoefficients = 3
)

// VerificationCost returns the cost of verifying a proof of p, in tenths of a unit of
// block cost. It does not depend on the proof.
func VerificationCost(p Proposition) int64 {
	switch p := p.(type) {
	case ProveDlog:
		return costVerifyDlog
	case ProveDHTuple:
		return costVerifyDHTuple
	case And:
		return costVerifyConnective + verificationCosts(p.Children)
	case Or:
		return costVerifyConnective + verificationCosts(p.Children)
	case Threshold:
		n := int64(len(p.Children))
		coefficients := n - int64(p.K)
		return costParsePolynomial + costParseCoefficient*coefficients +
			n*(costEvaluatePolynomial+costEvaluateCoefficients*coefficients) +
			costVerifyConnective + verificationCosts(p.Children)
	default:
		return 0
	}
}

func verificationCosts(children []Proposition) int64 {
	cost := int64(0)
	for _, child := range children {
		cost += VerificationCost(child)
	}
	return cost
}

// VerifyProof reports whether a proof shows that p holds and signs the message. It is
// always false for a trivial proposition, which needs no proof.
func VerifyProof(p Proposition, message, proof []byte) bool {
	if len(proof) == 0 {
		return false
	}
	v := verifier{proof: proof}
	root, ok := v.readChallenge()
	if !ok || !v.verify(p, root) {
		return false
	}
	return challengeOf(v.transcript, message) == root
}

type challenge [challengeSize]byte

// challengeOf returns the challenge for the commitments in a transcript.
func challengeOf(transcript, message []byte) challenge {
	digest := crypto.Blake2b256(transcript, message)
	return challenge(digest[:challengeSize])
}

// verifier reads a proof and recalculates the commitments of the prover from it.
type verifier struct {
	proof []byte
	// transcript is what the challenge of the root is a hash of.
	transcript []byte
}

// read returns the next n bytes of the proof. As in the reference node, there are fewer
// if the proof ends. Bytes after the last response are ignored.
func (v *verifier) read(n int) []byte {
	n = min(n, len(v.proof))
	b := v.proof[:n]
	v.proof = v.proof[n:]
	return b
}

func (v *verifier) readChallenge() (challenge, bool) {
	b := v.read(challengeSize)
	if len(b) != challengeSize {
		return challenge{}, false
	}
	return challenge(b), true
}

// verify handles a proposition whose challenge is known. It fails if there is no proof
// of such a proposition.
func (v *verifier) verify(p Proposition, c challenge) bool {
	switch p := p.(type) {
	case ProveDlog:
		z, e := v.response(), new(big.Int).SetBytes(c[:])
		v.transcript = appendLeaf(v.transcript, p, commitment(crypto.Generator(), p.Value, z, e))
	case ProveDHTuple:
		z, e := v.response(), new(big.Int).SetBytes(c[:])
		v.transcript = appendLeaf(v.transcript, p, commitment(p.G, p.U, z, e), commitment(p.H, p.V, z, e))
	case And:
		v.transcript = appendConnective(v.transcript, p, len(p.Children))
		for _, child := range p.Children {
			if !v.verify(child, c) {
				return false
			}
		}
	case Or:
		return v.verifyOr(p, c)
	case Threshold:
		return v.verifyThreshold(p, c)
	default:
		return false
	}
	return true
}

func (v *verifier) response() *big.Int { return new(big.Int).SetBytes(v.read(responseSize)) }

// commitment returns the first message of a prover: base^z / public^e.
func commitment(base, public crypto.Point, z, e *big.Int) crypto.Point {
	return base.Exponentiate(z).Multiply(public.Exponentiate(e).Negate())
}

// verifyOr reads the challenges of all children but the last. The exclusive or of all of
// them is the challenge of the parent.
func (v *verifier) verifyOr(p Or, c challenge) bool {
	if len(p.Children) == 0 {
		return false
	}
	v.transcript = appendConnective(v.transcript, p, len(p.Children))
	last := len(p.Children) - 1
	for _, child := range p.Children[:last] {
		own, ok := v.readChallenge()
		if !ok || !v.verify(child, own) {
			return false
		}
		for i := range c {
			c[i] ^= own[i]
		}
	}
	return v.verify(p.Children[last], c)
}

// verifyThreshold reads a polynomial whose value at zero is the challenge of the parent.
// Its value at i is the challenge of child i, counted from one.
func (v *verifier) verifyThreshold(p Threshold, c challenge) bool {
	if p.K < 0 || p.K > len(p.Children) || len(p.Children) > maxThresholdChildren {
		return false
	}
	v.transcript = appendConnective(v.transcript, p, len(p.Children))
	q := polynomial{crypto.DecodeField192(c)}
	// If the proof ends early, the coefficients that are not complete are missing.
	b := v.read((len(p.Children) - p.K) * challengeSize)
	for ; len(b) >= challengeSize; b = b[challengeSize:] {
		q = append(q, crypto.DecodeField192([challengeSize]byte(b)))
	}
	for i, child := range p.Children {
		if !v.verify(child, q.at(i+1).Encode()) {
			return false
		}
	}
	return true
}

// polynomial holds coefficients, starting with the constant one.
type polynomial []crypto.Field192

func (q polynomial) at(x int) crypto.Field192 {
	var value crypto.Field192
	for i := len(q) - 1; i >= 0; i-- {
		value = value.Multiply(crypto.Field192{uint64(x)}).Add(q[i]) //nolint:gosec // at most 255
	}
	return value
}

const (
	transcriptConnective = 0
	transcriptLeaf       = 1

	transcriptAnd       = 0
	transcriptOr        = 1
	transcriptThreshold = 2
)

func appendConnective(b []byte, p Proposition, children int) []byte {
	b = append(b, transcriptConnective)
	switch p := p.(type) {
	case And:
		b = append(b, transcriptAnd)
	case Or:
		b = append(b, transcriptOr)
	case Threshold:
		b = append(b, transcriptThreshold, byte(p.K)) //nolint:gosec // at most 255
	}
	return binary.BigEndian.AppendUint16(b, uint16(children)) //nolint:gosec // wraps in the reference node
}

// appendLeaf writes a leaf as the script that consists of it, with its commitments.
func appendLeaf(b []byte, p Proposition, commitments ...crypto.Point) []byte {
	// The script has one segregated constant, which is its whole body.
	script := []byte{treeHasConstants, 1, byte(SigmaProp), p.propositionCode()}
	var points []crypto.Point
	switch p := p.(type) {
	case ProveDlog:
		points = []crypto.Point{p.Value}
	case ProveDHTuple:
		points = []crypto.Point{p.G, p.H, p.U, p.V}
	}
	script = append(appendPoints(script, points), byte(ConstantPlaceholder), 0)
	b = binary.BigEndian.AppendUint16(append(b, transcriptLeaf), uint16(len(script))) //nolint:gosec // small
	b = append(b, script...)
	encoded := appendPoints(nil, commitments)
	b = binary.BigEndian.AppendUint16(b, uint16(len(encoded))) //nolint:gosec // small
	return append(b, encoded...)
}

func appendPoints(b []byte, points []crypto.Point) []byte {
	for _, p := range points {
		encoded := p.Encode()
		b = append(b, encoded[:]...)
	}
	return b
}
