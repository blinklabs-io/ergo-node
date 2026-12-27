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

package conformance

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/blake2b"
)

func headerID(t *testing.T, header string) string {
	t.Helper()
	b, err := hex.DecodeString(header)
	require.NoError(t, err)
	id := blake2b.Sum256(b)
	return hex.EncodeToString(id[:])
}

// parentID returns the parent named by a binary header, after its version.
func parentID(header string) string { return header[2:66] }

func TestCorpusBlocks(t *testing.T) {
	t.Parallel()
	blocks, err := Corpus()
	require.NoError(t, err)
	require.NotEmpty(t, blocks)
	for _, b := range blocks {
		t.Run(b.Entry.Name(), func(t *testing.T) {
			t.Parallel()
			assert.NotEmpty(t, b.Entry.Covers)
			assert.Equal(t, b.Entry.HeaderID, b.ID)
			assert.Equal(t, b.Entry.Height, b.Height)
			assert.Equal(t, b.ID, headerID(t, b.Header))
			assert.NotEmpty(t, b.TransactionIDs)
			assert.Len(t, b.WitnessIDs, len(b.TransactionIDs))
			for _, section := range []string{b.BlockTransactions, b.Extension, b.ADProofs} {
				require.Greater(t, len(section), 64)
				assert.Equal(t, b.ID, section[:64])
			}

			require.Len(t, b.Parents, min(int(b.Height)-1, 10))
			child := b.Header
			for _, parent := range b.Parents {
				assert.Equal(t, parentID(child), headerID(t, parent))
				child = parent
			}
			votingLength := map[string]uint32{"mainnet": 1024, "testnet": 128}[b.Entry.Network]
			require.NotZero(t, votingLength)
			assert.Equal(t, b.Height >= votingLength, b.EpochExtension != nil)
		})
	}
}

func TestCorpusCoversEveryBoundary(t *testing.T) {
	t.Parallel()
	blocks, err := Corpus()
	require.NoError(t, err)
	versions := map[uint32]byte{}
	for _, b := range blocks {
		if b.Entry.Network == "mainnet" {
			versions[b.Height] = b.Version
		}
	}
	for height, version := range map[uint32]byte{
		1:       1,
		417791:  1,
		417792:  2,
		777216:  2,
		777217:  2,
		844672:  2,
		844673:  2,
		889855:  2,
		889856:  3,
		1628159: 3,
		1628160: 4,
		1884999: 4,
		1885000: 4,
	} {
		assert.Equal(t, version, versions[height], "height %d", height)
	}
}

func TestCorpusChecksum(t *testing.T) {
	t.Parallel()
	index, err := CorpusIndex()
	require.NoError(t, err)
	require.NotEmpty(t, index)
	entry := index[0]
	other := sha256.Sum256(nil)
	entry.SHA256 = hex.EncodeToString(other[:])
	_, err = readCorpusFile(entry)
	require.ErrorContains(t, err, "checksum")
}
