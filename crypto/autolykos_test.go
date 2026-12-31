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
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These are the steps behind a hit. Package consensus tests whole headers.
func TestReferenceTableElements(t *testing.T) {
	t.Parallel()
	const count = 32
	responses, err := conformance.Responses[struct {
		Name       string   `json:"name"`
		Version    int8     `json:"version"`
		Height     uint32   `json:"height"`
		Message    string   `json:"message"`
		PublicKey  string   `json:"publicKey"`
		OneTimeKey string   `json:"oneTimeKey"`
		Seed       string   `json:"seed"`
		TableSize  uint32   `json:"tableSize"`
		Indexes    []uint32 `json:"indexes"`
		Elements   []string `json:"elements"`
	}]("pow")
	require.NoError(t, err)
	versions := map[int8]int{}
	for _, r := range responses {
		if len(r.Indexes) == 0 {
			continue
		}
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			decode := func(s string) []byte {
				b, err := hex.DecodeString(s)
				require.NoError(t, err)
				return b
			}
			require.Equal(t, r.Indexes, autolykosIndexes(count, r.TableSize, decode(r.Seed)))
			pk, err := ReadPoint(codec.NewReader(decode(r.PublicKey)))
			require.NoError(t, err)
			w, err := ReadPoint(codec.NewReader(decode(r.OneTimeKey)))
			require.NoError(t, err)
			solution := AutolykosSolution{PublicKey: pk, OneTimeKey: w}
			height, h := binary.BigEndian.AppendUint32(nil, r.Height), newAutolykosHash()
			for i, index := range r.Indexes {
				var element *big.Int
				if r.Version == autolykosVersion1 {
					element = h.elementV1(index, decode(r.Message), &solution)
				} else {
					element = new(big.Int).SetBytes(h.element(index, height))
				}
				assert.Equal(t, r.Elements[i], element.String())
			}
		})
		versions[r.Version]++
	}
	for _, version := range []int8{1, 2, 3, 4} {
		assert.NotZero(t, versions[version], "version %d", version)
	}
}
