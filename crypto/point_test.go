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

package crypto

import (
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type groupRequest struct {
	Name     string   `json:"name"`
	Function string   `json:"function"`
	Points   []string `json:"points"`
	Exponent string   `json:"exponent"`
}

type groupResponse struct {
	Name  string `json:"name"`
	Point string `json:"point"`
	Error string `json:"error"`
}

func TestReferencePoints(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[groupRequest]("group")
	require.NoError(t, err)
	responses, err := conformance.Responses[groupResponse]("group")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	require.NotEmpty(t, requests)

	for i, req := range requests {
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, req.Name, want.Name)
			points := make([]Point, len(req.Points))
			var err error
			for i, p := range req.Points {
				data, hexErr := hex.DecodeString(p)
				require.NoError(t, hexErr)
				if points[i], err = ReadPoint(codec.NewReader(data)); err != nil {
					break
				}
			}
			if want.Error != "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			var got Point
			switch req.Function {
			case "decode":
				got = points[0]
			case "negate":
				got = points[0].Negate()
			case "multiply":
				got = points[0].Multiply(points[1])
			case "exponentiate":
				exponent, ok := new(big.Int).SetString(req.Exponent, 10)
				require.True(t, ok)
				before := new(big.Int).Set(exponent)
				got = points[0].Exponentiate(exponent)
				require.Equal(t, before, exponent)
			default:
				t.Fatalf("unknown function %q", req.Function)
			}
			encoded := got.Encode()
			assert.Equal(t, want.Point, hex.EncodeToString(encoded[:]))
			assert.Equal(t, encoded == [PointSize]byte{}, got.IsIdentity())
		})
	}
}

// Every route to a point gives the same representation, so == compares points.
func TestPointsAreComparable(t *testing.T) {
	t.Parallel()
	g := Generator()
	decoded := g.Encode()
	read, err := ReadPoint(codec.NewReader(decoded[:]))
	require.NoError(t, err)
	assert.True(t, g == read)
	assert.True(t, g.Multiply(g) == g.Exponentiate(big.NewInt(2)))
	assert.True(t, g.Negate().Negate() == g)
	assert.True(t, g.Exponentiate(big.NewInt(-1)) == g.Negate())
	assert.True(t, g.Multiply(g.Negate()) == Point{})
	assert.True(t, g.Exponentiate(GroupOrder()) == Point{})
	assert.True(t, Point{}.Negate() == Point{})
	assert.False(t, g == g.Negate())
}

func BenchmarkExponentiate(b *testing.B) {
	p := Generator().Exponentiate(big.NewInt(12345))
	k := new(big.Int).Sub(GroupOrder(), big.NewInt(98765))
	for b.Loop() {
		p.Exponentiate(k)
	}
}

func BenchmarkReadPoint(b *testing.B) {
	data := Generator().Encode()
	for b.Loop() {
		if _, err := ReadPoint(codec.NewReader(data[:])); err != nil {
			b.Fatal(err)
		}
	}
}
