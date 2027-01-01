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
	"encoding/hex"
	"fmt"
	"math/big"
	"testing"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// randomProposition returns a proposition and the secrets of most of its leaves.
func (p *prover) randomProposition(depth int, secrets map[Proposition]*big.Int) Proposition {
	r := int(p.bytes(1)[0])
	if depth == 0 || r < 40 {
		w := p.scalar()
		var leaf Proposition = ProveDlog{crypto.Generator().Exponentiate(w)}
		if r%3 == 0 {
			g, h := crypto.Generator().Exponentiate(p.scalar()), crypto.Generator().Exponentiate(p.scalar())
			leaf = ProveDHTuple{g, h, g.Exponentiate(w), h.Exponentiate(w)}
		}
		if r%5 != 0 {
			secrets[leaf] = w
		}
		return leaf
	}
	children := make([]Proposition, 1+int(p.bytes(1)[0])%4)
	for i := range children {
		children[i] = p.randomProposition(depth-1, secrets)
	}
	switch r % 3 {
	case 0:
		return And{children}
	case 1:
		return Or{children}
	default:
		return Threshold{int(p.bytes(1)[0]) % (len(children) + 1), children}
	}
}

func TestProveAndVerify(t *testing.T) {
	t.Parallel()
	valid := 0
	for i := range 150 {
		p := newProver(fmt.Sprintf("round trip %d", i))
		secrets := map[Proposition]*big.Int{}
		proposition := p.randomProposition(i%4, secrets)
		provable := !p.plan(proposition, secrets).simulated
		proof := p.prove(proposition, secrets, []byte("message"))
		require.Equal(t, provable, VerifyProof(proposition, []byte("message"), proof), i)
		assert.False(t, VerifyProof(proposition, []byte("other"), proof), i)
		if provable {
			valid++
		}
	}
	assert.Greater(t, valid, 50)
}

func TestField192(t *testing.T) {
	t.Parallel()
	p := newProver("field")
	for range 50 {
		a, b, c := crypto.DecodeField192(p.challenge()), crypto.DecodeField192(p.challenge()), crypto.DecodeField192(p.challenge())
		assert.Equal(t, a.Multiply(b), b.Multiply(a))
		assert.Equal(t, a.Multiply(b.Add(c)), a.Multiply(b).Add(a.Multiply(c)))
		assert.Equal(t, crypto.Field192{1}, a.Multiply(a.Invert()))
	}
}

type proofRequest struct {
	Name         string `json:"name"`
	Op           string `json:"op"`
	Proposition  string `json:"proposition"`
	Message      string `json:"message"`
	Proof        string `json:"proof"`
	A            string `json:"a"`
	B            string `json:"b"`
	Coefficients string `json:"coefficients"`
	At           []int  `json:"at"`
}

type proofResponse struct {
	Name    string   `json:"name"`
	Valid   bool     `json:"valid"`
	Cost    int64    `json:"cost"`
	Product string   `json:"product"`
	Inverse string   `json:"inverse"`
	Values  []string `json:"values"`
}

func TestReferenceProofs(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[proofRequest]("proofs")
	require.NoError(t, err)
	responses, err := conformance.Responses[proofResponse]("proofs")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	for i, req := range requests {
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, req.Name, want.Name)
			if req.Op == "field" {
				checkField(t, req, want)
				return
			}
			p, err := NewReader(decodeHex(t, req.Proposition), Version{}).Proposition()
			require.NoError(t, err)
			assert.Equal(t, want.Valid, VerifyProof(p, decodeHex(t, req.Message), decodeHex(t, req.Proof)))
			assert.Equal(t, want.Cost, VerificationCost(p))
		})
	}
}

func checkField(t *testing.T, req proofRequest, want proofResponse) {
	t.Helper()
	element := func(b []byte) crypto.Field192 {
		return crypto.DecodeField192([crypto.Field192Size]byte(b))
	}
	text := func(f crypto.Field192) string {
		b := f.Encode()
		return hex.EncodeToString(b[:])
	}
	a := element(decodeHex(t, req.A))
	assert.Equal(t, want.Product, text(a.Multiply(element(decodeHex(t, req.B)))))
	assert.Equal(t, want.Inverse, text(a.Invert()))
	q := polynomial{a}
	for b := decodeHex(t, req.Coefficients); len(b) > 0; b = b[crypto.Field192Size:] {
		q = append(q, element(b[:crypto.Field192Size]))
	}
	for i, x := range req.At {
		assert.Equal(t, want.Values[i], text(q.at(x)))
	}
}

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func FuzzVerifyProof(f *testing.F) {
	f.Add([]byte{0x98, 0, 0}, []byte{1})
	for i := range 8 {
		p := newProver(fmt.Sprintf("fuzz %d", i))
		secrets := map[Proposition]*big.Int{}
		q := p.randomProposition(i%4, secrets)
		var w Writer
		require.NoError(f, w.Proposition(q))
		f.Add(w.Result(), p.prove(q, secrets, nil))
	}
	f.Fuzz(func(t *testing.T, proposition, proof []byte) {
		p, err := NewReader(proposition, Version{}).Proposition()
		if err != nil {
			return
		}
		VerifyProof(p, nil, proof)
	})
}
