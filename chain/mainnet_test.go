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
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/blinklabs-io/ergo-node/chain"
	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/storage"
	"github.com/stretchr/testify/require"
)

// headersEnv names a directory with every mainnet header from genesis, in files named
// *.bin whose names sort by height. Each header follows its length in two bytes.
const headersEnv = "ERGO_NODE_MAINNET_HEADERS"

func TestMainnetHeaders(t *testing.T) {
	t.Parallel()
	dir := os.Getenv(headersEnv)
	if dir == "" {
		t.Skip(headersEnv + " is not set")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.bin"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	db, err := storage.Open(t.TempDir(), storage.Options{NoSync: true})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	network := params.Mainnet()
	c := chain.New(db, chain.Options{Network: network, Checkpoint: network.Checkpoint, KeepVersions: 200})

	start, last := time.Now(), (*sigma.Header)(nil)
	for _, name := range files {
		headers := readHeaders(t, name)
		for len(headers) > 0 {
			part := headers[:min(len(headers), 400)]
			_, err := c.Append(part...)
			require.NoError(t, err)
			last, headers = part[len(part)-1], headers[len(part):]
		}
	}
	best, err := c.Best()
	require.NoError(t, err)
	require.Equal(t, last.ID, best.ID)
	t.Logf("%d headers, total difficulty %d, in %s", best.Height, best.TotalDifficulty, time.Since(start))
}

func readHeaders(t *testing.T, name string) []*sigma.Header {
	t.Helper()
	f, err := os.Open(name)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	var headers []*sigma.Header
	for {
		var size [2]byte
		if _, err := io.ReadFull(f, size[:]); errors.Is(err, io.EOF) {
			return headers
		}
		require.NoError(t, err)
		data := make([]byte, binary.BigEndian.Uint16(size[:]))
		_, err = io.ReadFull(f, data)
		require.NoError(t, err)
		h, err := ledger.ReadHeader(codec.NewReader(data))
		require.NoError(t, err)
		headers = append(headers, h)
	}
}
