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

package state_test

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/state"
	"github.com/blinklabs-io/ergo-node/storage"
	"github.com/stretchr/testify/require"
)

// mainnetTransaction has what the state uses. Outputs are serialized boxes.
type mainnetTransaction struct {
	ID         string   `json:"id"`
	Inputs     []string `json:"in"`
	DataInputs []string `json:"data"`
	Outputs    []string `json:"out"`
}

// TestMainnetState applies mainnet blocks from the first one, and undoes the last ones. The
// headers commit to the state and the AD proofs of every block. See
// conformance/README.md.
func TestMainnetState(t *testing.T) {
	t.Parallel()
	dir := os.Getenv("ERGO_NODE_MAINNET_BLOCKS")
	if dir == "" {
		t.Skip("ERGO_NODE_MAINNET_BLOCKS is not set")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	db, err := storage.Open(t.TempDir(), storage.Options{NoSync: true})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	u := open(t, db, params.Mainnet(), state.DefaultKeepVersions)
	var last []block
	start := time.Now()
	var applying time.Duration
	for _, name := range files {
		for _, b := range readMainnetBlocks(t, name) {
			begin := time.Now()
			_, err := u.Apply(b.header, b.changes, nil)
			require.NoError(t, err, "height %d", b.header.Height)
			applying += time.Since(begin)
			if last = append(last, b); len(last) > state.DefaultKeepVersions {
				last = last[1:]
			}
		}
	}
	end := u.Version()
	require.NotEmpty(t, last)
	require.NoError(t, u.Rollback(last[0].header.ParentID, nil))
	require.Equal(t, last[0].header.Height-1, u.Version().Height)
	for _, b := range last {
		_, err := u.Apply(b.header, b.changes, nil)
		require.NoError(t, err)
	}
	require.Equal(t, end, u.Version())
	t.Logf("%d blocks in %s, %s of it in Apply", end.Height, time.Since(start), applying)
}

func readMainnetBlocks(t *testing.T, name string) []block {
	t.Helper()
	f, err := os.Open(name) //nolint:gosec // the caller names the directory
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	z, err := gzip.NewReader(f)
	require.NoError(t, err)
	lines := bufio.NewScanner(z)
	lines.Buffer(nil, 64<<20)
	var blocks []block
	for lines.Scan() {
		var data struct {
			Header       string               `json:"header"`
			Transactions []mainnetTransaction `json:"txs"`
		}
		require.NoError(t, json.Unmarshal(lines.Bytes(), &data))
		h, err := ledger.ReadHeader(codec.NewReader(unhex(t, data.Header)))
		require.NoError(t, err)
		txs := &ledger.BlockTransactions{HeaderID: h.ID, BlockVersion: h.Version}
		version := ledger.ScriptVersion(h.Version)
		for _, d := range data.Transactions {
			tx := &ledger.Transaction{ID: crypto.Digest(unhex(t, d.ID))}
			for _, id := range d.Inputs {
				tx.Inputs = append(tx.Inputs, ledger.Input{BoxID: crypto.Digest(unhex(t, id))})
			}
			for _, id := range d.DataInputs {
				tx.DataInputs = append(tx.DataInputs, crypto.Digest(unhex(t, id)))
			}
			for _, out := range d.Outputs {
				b, err := sigma.NewReader(unhex(t, out), version).Box()
				require.NoError(t, err)
				tx.Outputs = append(tx.Outputs, b.BoxCandidate)
			}
			txs.Transactions = append(txs.Transactions, tx)
		}
		changes, err := txs.Changes()
		require.NoError(t, err)
		blocks = append(blocks, block{h, changes})
	}
	require.NoError(t, lines.Err())
	return blocks
}
