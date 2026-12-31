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
	"testing"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferenceAddresses(t *testing.T) {
	t.Parallel()
	type request struct {
		Name    string  `json:"name"`
		Op      string  `json:"op"`
		Network string  `json:"network"`
		Tree    *string `json:"tree"`
		Address string  `json:"address"`
	}
	type response struct {
		Error   *string `json:"error"`
		Address string  `json:"address"`
		Type    byte    `json:"type"`
		Content string  `json:"content"`
		Tree    string  `json:"tree"`
	}
	requests, err := conformance.Requests[request]("addresses")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("addresses")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	convert := func(req request, prefix byte) (*Address, error) {
		if req.Tree == nil {
			return ParseAddress(prefix, req.Address)
		}
		data, err := hex.DecodeString(*req.Tree)
		require.NoError(t, err)
		tree, err := NewReader(data, addressVersion).ErgoTree()
		if err != nil {
			return nil, err
		}
		return AddressOf(tree)
	}
	for i, req := range requests {
		if req.Op != "address" {
			continue
		}
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			network, err := params.ByName(req.Network)
			require.NoError(t, err)
			a, err := convert(req, network.AddressPrefix)
			if want.Error != nil {
				require.Error(t, err, "the reference node: %s", *want.Error)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, a)
			assert.Equal(t, want.Address, a.Encode(network.AddressPrefix))
			assert.Equal(t, want.Type, byte(a.Type))
			assert.Equal(t, want.Content, hex.EncodeToString(a.Content))
			w := NewWriter(addressVersion)
			require.NoError(t, w.ErgoTree(a.Tree()))
			assert.Equal(t, want.Tree, hex.EncodeToString(w.Result()))
		})
	}
}

func TestAddressesOfContracts(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[struct {
		Op      string `json:"op"`
		Network string `json:"network"`
	}]("addresses")
	require.NoError(t, err)
	responses, err := conformance.Responses[map[string]any]("addresses")
	require.NoError(t, err)
	checked := 0
	for i, req := range requests {
		if req.Op != "contracts" {
			continue
		}
		network, err := params.ByName(req.Network)
		require.NoError(t, err)
		for _, name := range []string{"fee", "emission", "payToReemission", "reemission"} {
			text, ok := responses[i][name].(string)
			require.True(t, ok, name)
			data, err := hex.DecodeString(text)
			require.NoError(t, err)
			tree, err := NewReader(data, addressVersion).ErgoTree()
			require.NoError(t, err)
			a, err := AddressOf(tree)
			require.NoError(t, err)
			parsed, err := ParseAddress(network.AddressPrefix, a.Encode(network.AddressPrefix))
			require.NoError(t, err)
			w := NewWriter(addressVersion)
			require.NoError(t, w.ErgoTree(parsed.Tree()))
			assert.Equal(t, text, hex.EncodeToString(w.Result()), name)
			checked++
		}
	}
	assert.NotZero(t, checked)
}
