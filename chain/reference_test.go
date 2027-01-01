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

package chain_test

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/blinklabs-io/ergo-node/chain"
	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type headersRequest struct {
	Name       string `json:"name"`
	Network    string `json:"network"`
	Checkpoint *struct {
		Height uint32 `json:"height"`
		ID     string `json:"id"`
	} `json:"checkpoint"`
	KeepVersions *int32 `json:"keepVersions"`
	Steps        []struct {
		Append     string `json:"append"`
		Invalidate string `json:"invalidate"`
	} `json:"steps"`
}

type headersResponse struct {
	Error string `json:"error"`
	Steps []struct {
		Rule        consensus.Rule `json:"rule"`
		Recoverable bool           `json:"recoverable"`
		Best        string         `json:"best"`
		Score       string         `json:"score"`
	} `json:"steps"`
	// Chain has the best chain from height 1.
	Chain []string `json:"chain"`
}

func digest(t *testing.T, s string) crypto.Digest {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	require.Len(t, b, crypto.DigestSize)
	return crypto.Digest(b)
}

func TestReferenceChains(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[headersRequest]("headers")
	require.NoError(t, err)
	responses, err := conformance.Responses[headersResponse]("headers")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	for i, req := range requests {
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			testReferenceChain(t, req, responses[i])
		})
	}
}

func testReferenceChain(t *testing.T, req headersRequest, want headersResponse) {
	t.Helper()
	require.Empty(t, want.Error)
	require.Len(t, want.Steps, len(req.Steps))
	network, err := params.ByName(req.Network)
	require.NoError(t, err)
	options := chain.Options{Network: network, KeepVersions: 200}
	if req.KeepVersions != nil {
		options.KeepVersions = *req.KeepVersions
	}
	if p := req.Checkpoint; p != nil {
		options.Checkpoint = &params.Checkpoint{Height: p.Height, BlockID: params.ID(digest(t, p.ID))}
	}
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	c := chain.New(db, options)

	for i, step := range req.Steps {
		want := want.Steps[i]
		if step.Invalidate != "" {
			require.NoError(t, c.Invalidate(digest(t, step.Invalidate)))
		} else {
			data, err := hex.DecodeString(step.Append)
			require.NoError(t, err)
			h, err := ledger.ReadHeader(codec.NewReader(data))
			require.NoError(t, err)
			_, err = c.Append(h)
			var rejected *consensus.RuleError
			if want.Rule == 0 {
				require.NoError(t, err, "step %d", i)
			} else {
				require.True(t, errors.As(err, &rejected), "step %d: %v instead of rule %d", i, err, want.Rule)
				require.Equal(t, want.Rule, rejected.Rule, "step %d: %v", i, err)
				require.Equal(t, want.Recoverable, rejected.Recoverable(), "step %d", i)
			}
		}
		best, err := c.Best()
		if want.Best == "" {
			require.ErrorIs(t, err, chain.ErrNotFound, "step %d", i)
			continue
		}
		require.NoError(t, err, "step %d", i)
		require.Equal(t, want.Best, hex.EncodeToString(best.ID[:]), "step %d", i)
		require.Equal(t, want.Score, best.TotalDifficulty.String(), "step %d", i)
	}
	for i, id := range want.Chain {
		got, err := c.BestID(uint32(i) + 1)
		require.NoError(t, err)
		assert.Equal(t, id, hex.EncodeToString(got[:]), "height %d", i+1)
	}
	_, err = c.BestID(uint32(len(want.Chain)) + 1)
	require.ErrorIs(t, err, chain.ErrNotFound)
}
