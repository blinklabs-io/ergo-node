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
	"slices"
	"testing"

	"github.com/blinklabs-io/ergo-node/chain"
	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forks returns headers that the reference node accepted, in their order, and the
// chain that it selected among them.
func forks(t *testing.T) ([]*sigma.Header, []string) {
	t.Helper()
	const name = "devnet forks"
	requests, err := conformance.Requests[headersRequest]("headers")
	require.NoError(t, err)
	responses, err := conformance.Responses[headersResponse]("headers")
	require.NoError(t, err)
	at := slices.IndexFunc(requests, func(r headersRequest) bool { return r.Name == name })
	require.GreaterOrEqual(t, at, 0)
	headers := make([]*sigma.Header, 0, len(requests[at].Steps))
	for i, step := range requests[at].Steps {
		if responses[at].Steps[i].Rule == 0 {
			data, err := hex.DecodeString(step.Append)
			require.NoError(t, err)
			h, err := ledger.ReadHeader(codec.NewReader(data))
			require.NoError(t, err)
			headers = append(headers, h)
		}
	}
	return headers, responses[at].Chain
}

func memory(t *testing.T) storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

func requireRule(t *testing.T, want consensus.Rule, err error) {
	t.Helper()
	var rejected *consensus.RuleError
	require.True(t, errors.As(err, &rejected), "%v", err)
	require.Equal(t, want, rejected.Rule)
}

func requireChain(t *testing.T, c *chain.Chain, want []string) {
	t.Helper()
	for i, id := range want {
		got, err := c.BestID(uint32(i) + 1)
		require.NoError(t, err)
		require.Equal(t, id, hex.EncodeToString(got[:]), "height %d", i+1)
	}
	_, err := c.BestID(uint32(len(want)) + 1)
	require.ErrorIs(t, err, chain.ErrNotFound)
}

func TestAppendTogether(t *testing.T) {
	t.Parallel()
	headers, want := forks(t)
	db := memory(t)
	options := chain.Options{Network: params.Devnet(), KeepVersions: 200}
	n, err := chain.New(db, options).Append(headers...)
	require.NoError(t, err)
	require.Equal(t, len(headers), n)

	// Another chain on the same database continues from there.
	c := chain.New(db, options)
	requireChain(t, c, want)
	for _, h := range headers {
		got, err := c.Header(h.ID)
		require.NoError(t, err)
		require.Equal(t, h, got)
	}
	n, err = c.Append(headers[0])
	requireRule(t, consensus.RuleAlreadyApplied, err)
	require.Zero(t, n)
}

func TestAppendStopsAtRejectedHeader(t *testing.T) {
	t.Parallel()
	headers, _ := forks(t)
	const at = 50
	bad := *headers[at]
	bad.NBits = 0x04100000
	bad.ID[0] ^= 1
	c := chain.New(memory(t), chain.Options{Network: params.Devnet(), KeepVersions: 200})
	n, err := c.Append(slices.Concat(headers[:at], []*sigma.Header{&bad}, headers[at:])...)
	requireRule(t, consensus.RuleProofOfWork, err)
	require.Equal(t, at, n)
	_, err = c.Info(headers[at-1].ID)
	require.NoError(t, err)
	_, err = c.Info(headers[at].ID)
	require.ErrorIs(t, err, chain.ErrNotFound)
	n, err = c.Append(headers[at:]...)
	require.NoError(t, err)
	require.Equal(t, len(headers)-at, n)
}

// The reference history only counts full blocks, which the fixtures do not have.
func TestForkDepth(t *testing.T) {
	t.Parallel()
	headers, _ := forks(t)
	const keep = 10
	full := int32(0)
	c := chain.New(memory(t), chain.Options{
		Network: params.Devnet(), KeepVersions: keep, FullHeight: func() int32 { return full },
	})
	h := headers[len(headers)-1]
	_, err := c.Append(headers[:len(headers)-1]...)
	require.NoError(t, err)
	full = h.Height - 1 + keep
	_, err = c.Append(h)
	requireRule(t, consensus.RuleTooOld, err)
	full--
	_, err = c.Append(h)
	require.NoError(t, err)
}

func TestInvalidateGenesis(t *testing.T) {
	t.Parallel()
	headers, _ := forks(t)
	c := chain.New(memory(t), chain.Options{Network: params.Devnet(), KeepVersions: 200})
	_, err := c.Best()
	require.ErrorIs(t, err, chain.ErrNotFound)
	require.ErrorIs(t, c.Invalidate(crypto.Digest{}), chain.ErrNotFound)
	// The list has more than one genesis, so each has to go.
	_, err = c.Append(headers...)
	require.NoError(t, err)
	for _, h := range headers {
		if h.Height == consensus.GenesisHeight {
			require.NoError(t, c.Invalidate(h.ID))
		}
	}
	_, err = c.Best()
	require.ErrorIs(t, err, chain.ErrNotFound)
	requireChain(t, c, nil)
	for _, h := range headers {
		info, err := c.Info(h.ID)
		require.NoError(t, err)
		require.True(t, info.Invalid)
	}
}

// After an invalid block, the chain with the most difficulty is the best, even if
// another one is higher or part of it was found invalid before.
func TestBestAfterInvalidBlocks(t *testing.T) {
	t.Parallel()
	headers, _ := forks(t)
	c := chain.New(memory(t), chain.Options{Network: params.Devnet(), KeepVersions: 200})
	_, err := c.Append(headers...)
	require.NoError(t, err)
	for {
		best, err := c.Best()
		if errors.Is(err, chain.ErrNotFound) {
			break
		}
		require.NoError(t, err)
		for _, h := range headers {
			info, err := c.Info(h.ID)
			require.NoError(t, err)
			if !info.Invalid {
				require.LessOrEqual(t, info.TotalDifficulty.Cmp(best.TotalDifficulty), 0)
			}
		}
		require.NoError(t, c.Invalidate(best.ID))
	}
}
