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

package ledger

import (
	"encoding/hex"
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferenceTransactions(t *testing.T) {
	t.Parallel()
	type request struct {
		Name          string `json:"name"`
		Type          string `json:"type"`
		Bytes         string `json:"bytes"`
		ScriptVersion byte   `json:"scriptVersion"`
	}
	type response struct {
		Name      string  `json:"name"`
		Error     *string `json:"error"`
		ID        string  `json:"id"`
		WitnessID string  `json:"witnessId"`
		Bytes     string  `json:"bytes"`
		Remaining int     `json:"remaining"`
	}
	requests, err := conformance.Requests[request]("ledger")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("ledger")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	ran := 0
	for i, req := range requests {
		if req.Type != "transaction" {
			continue
		}
		ran++
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, req.Name, want.Name)
			data, err := hex.DecodeString(req.Bytes)
			require.NoError(t, err)
			version := sigma.Version{Activated: req.ScriptVersion, Tree: req.ScriptVersion}
			r, w := sigma.NewReader(data, version), sigma.NewWriter(version)
			tx, err := ReadTransaction(r)
			if err == nil {
				err = tx.Write(w)
			}
			if want.Error != nil {
				require.Error(t, err, "the reference node: %s", *want.Error)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, tx)
			witness := tx.WitnessID()
			assert.Equal(t, want.Bytes, hex.EncodeToString(w.Result()))
			assert.Equal(t, want.Remaining, r.Remaining())
			assert.Equal(t, want.ID, hex.EncodeToString(tx.ID[:]))
			assert.Equal(t, want.WitnessID, hex.EncodeToString(witness[:]))
		})
	}
	require.NotZero(t, ran)
}

func TestCorpusTransactions(t *testing.T) {
	t.Parallel()
	blocks, err := conformance.Corpus()
	require.NoError(t, err)
	for _, block := range blocks {
		t.Run(block.Entry.Name(), func(t *testing.T) {
			t.Parallel()
			data, err := hex.DecodeString(block.BlockTransactions)
			require.NoError(t, err)
			r := codec.NewReader(data)
			section, err := ReadBlockTransactions(r)
			require.NoError(t, err)
			require.NotNil(t, section)
			assert.Zero(t, r.Remaining())
			assert.Equal(t, block.ID, hex.EncodeToString(section.HeaderID[:]))
			w := new(codec.Writer)
			require.NoError(t, section.Write(w))
			assert.Equal(t, block.BlockTransactions, hex.EncodeToString(w.Result()))

			require.Len(t, section.Transactions, len(block.TransactionIDs))
			version := ScriptVersion(section.BlockVersion)
			for i, tx := range section.Transactions {
				witness := tx.WitnessID()
				assert.Equal(t, block.TransactionIDs[i], hex.EncodeToString(tx.ID[:]))
				assert.Equal(t, block.WitnessIDs[i], hex.EncodeToString(witness[:]))
				message, err := tx.SigningMessage(version)
				require.NoError(t, err)
				assert.Equal(t, tx.ID, crypto.Blake2b256(message))
				for j, out := range tx.Outputs {
					// Every script that a network accepted can be written as it was read.
					w := sigma.NewWriter(version)
					require.NoError(t, w.ErgoTree(out.Tree))
					assert.Equal(t, out.Tree.Bytes, w.Result())

					box, err := tx.Box(uint16(j), version)
					require.NoError(t, err)
					require.NotNil(t, box)
					read, err := sigma.NewReader(box.Bytes, version).Box()
					require.NoError(t, err)
					require.NotNil(t, read)
					assert.Equal(t, box.ID, read.ID)
					assert.Equal(t, tx.ID, read.TransactionID)
					assert.Equal(t, uint16(j), box.Index)
					assert.Equal(t, uint16(j), read.Index)
				}
			}
		})
	}
}

// Some blocks spend their own outputs, which ties the computed box identifiers to
// those that the network used. Outputs after the first show that the identifier
// depends on the position.
func TestCorpusBoxIDs(t *testing.T) {
	t.Parallel()
	blocks, err := conformance.Corpus()
	require.NoError(t, err)
	first, later := 0, 0
	for _, block := range blocks {
		data, err := hex.DecodeString(block.BlockTransactions)
		require.NoError(t, err)
		section, err := ReadBlockTransactions(codec.NewReader(data))
		require.NoError(t, err)
		require.NotNil(t, section)
		created := map[crypto.Digest]int{}
		for _, tx := range section.Transactions {
			for _, in := range tx.Inputs {
				if output, ok := created[in.BoxID]; ok && output == 0 {
					first++
				} else if ok {
					later++
				}
			}
			for j := range tx.Outputs {
				box, err := tx.Box(uint16(j), ScriptVersion(section.BlockVersion))
				require.NoError(t, err)
				require.NotNil(t, box)
				created[box.ID] = j
			}
		}
	}
	assert.NotZero(t, first)
	assert.NotZero(t, later)
}

func TestTransactionLimits(t *testing.T) {
	t.Parallel()
	w := sigma.NewWriter(sigma.Version{})
	tx := &Transaction{Outputs: make([]sigma.BoxCandidate, maxOutputs+1)}
	require.ErrorIs(t, tx.Write(w), ErrMalformed)
	tx = &Transaction{Inputs: []Input{{Proof: make([]byte, 1<<16)}}}
	require.ErrorIs(t, tx.Write(w), ErrMalformed)
	_, err := tx.Box(0, sigma.Version{})
	require.ErrorIs(t, err, ErrMalformed)
}

func FuzzReadBlockTransactions(f *testing.F) {
	blocks, err := conformance.Corpus()
	require.NoError(f, err)
	for _, block := range blocks {
		if len(block.BlockTransactions) > 20_000 {
			continue
		}
		data, err := hex.DecodeString(block.BlockTransactions)
		require.NoError(f, err)
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		section, err := ReadBlockTransactions(codec.NewReader(data))
		if err == nil {
			require.NotEmpty(t, section.Transactions)
		}
	})
}
