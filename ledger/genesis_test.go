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

package ledger_test

import (
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenesisBoxes(t *testing.T) {
	t.Parallel()
	type request struct {
		Op      string `json:"op"`
		Network string `json:"network"`
	}
	type response struct {
		Genesis []string `json:"genesis"`
	}
	requests, err := conformance.Requests[request]("addresses")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("addresses")
	require.NoError(t, err)
	checked := 0
	for i, r := range requests {
		if r.Op != "contracts" {
			continue
		}
		network, err := params.ByName(r.Network)
		require.NoError(t, err)
		boxes, err := ledger.GenesisBoxes(network)
		require.NoError(t, err)
		var got []string
		for _, b := range boxes {
			got = append(got, hex.EncodeToString(b.Bytes))
		}
		assert.Equal(t, responses[i].Genesis, got)
		checked++
	}
	assert.NotZero(t, checked)
}

func TestChanges(t *testing.T) {
	t.Parallel()
	boxes, err := ledger.GenesisBoxes(params.Mainnet())
	require.NoError(t, err)
	require.NotEmpty(t, boxes)
	output := boxes[0].BoxCandidate
	first := &ledger.Transaction{
		ID:         crypto.Digest{1},
		Inputs:     []ledger.Input{{BoxID: crypto.Digest{9}}, {BoxID: crypto.Digest{8}}},
		DataInputs: []crypto.Digest{{7}, {6}, {7}},
		Outputs:    []sigma.BoxCandidate{output, output, output},
	}
	version := ledger.ScriptVersion(1)
	spent, err := first.Box(1, version)
	require.NoError(t, err)
	second := &ledger.Transaction{
		ID:         crypto.Digest{2},
		Inputs:     []ledger.Input{{BoxID: spent.ID}},
		DataInputs: []crypto.Digest{{5}},
	}
	block := &ledger.BlockTransactions{BlockVersion: 1, Transactions: []*ledger.Transaction{first, second}}
	c, err := block.Changes()
	require.NoError(t, err)
	assert.Equal(t, []crypto.Digest{{7}, {6}, {7}, {5}}, c.Read)
	assert.Equal(t, []crypto.Digest{{8}, {9}}, c.Spent)
	require.Len(t, c.Created, 2)
	assert.Less(t, string(c.Created[0].ID[:]), string(c.Created[1].ID[:]))

	// A box that is spent before it is created is in both lists, which the state rejects.
	block.Transactions = []*ledger.Transaction{second, first}
	c, err = block.Changes()
	require.NoError(t, err)
	assert.Contains(t, c.Spent, spent.ID)
	assert.Len(t, c.Created, 3)

	block.Transactions = []*ledger.Transaction{second, second}
	_, err = block.Changes()
	require.Error(t, err)
}
