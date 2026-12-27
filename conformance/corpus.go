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
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
)

//go:embed corpus
var corpus embed.FS

// CorpusEntry describes a captured block in corpus/index.json. Everything but
// the checksum is written by hand.
type CorpusEntry struct {
	Network  string `json:"network"`
	Height   uint32 `json:"height"`
	HeaderID string `json:"headerId"`
	// Covers says why the block is in the corpus.
	Covers string `json:"covers"`
	// SHA256 is the checksum of the uncompressed file.
	SHA256 string `json:"sha256"`
}

// Name identifies the block, as in "mainnet-417792".
func (e CorpusEntry) Name() string { return fmt.Sprintf("%s-%d", e.Network, e.Height) }

// CorpusBlock is a block that a network accepted. Fields hold hex. The sections
// are in their binary form, and the reference node checked that they belong to
// the header.
type CorpusBlock struct {
	Entry CorpusEntry `json:"-"`

	ID      string `json:"id"`
	Height  uint32 `json:"height"`
	Version byte   `json:"version"`

	Header            string `json:"header"`
	BlockTransactions string `json:"blockTransactions"`
	Extension         string `json:"extension"`
	ADProofs          string `json:"adProofs"`
	// Parents are the binary headers below the block, newest first. There are
	// ten, or fewer near genesis.
	Parents []string `json:"parents"`
	// EpochExtension is the extension of the first block of the voting epoch,
	// which carries the voted parameters. The first epoch has none.
	EpochExtension *string `json:"epochExtension"`

	TransactionsRoot string `json:"transactionsRoot"`
	ExtensionRoot    string `json:"extensionRoot"`
	ADProofsRoot     string `json:"adProofsRoot"`
	// TransactionIDs and WitnessIDs are in block order.
	TransactionIDs []string `json:"transactionIds"`
	WitnessIDs     []string `json:"witnessIds"`
	// ExtensionFields are key and value pairs in block order.
	ExtensionFields [][2]string `json:"extensionFields"`
}

// CorpusIndex lists the captured blocks.
func CorpusIndex() ([]CorpusEntry, error) {
	data, err := corpus.ReadFile("corpus/index.json")
	if err != nil {
		return nil, err
	}
	var entries []CorpusEntry
	err = json.Unmarshal(data, &entries)
	return entries, err
}

// Corpus reads every captured block.
func Corpus() ([]CorpusBlock, error) {
	entries, err := CorpusIndex()
	if err != nil {
		return nil, err
	}
	blocks := make([]CorpusBlock, len(entries))
	for i, e := range entries {
		data, err := readCorpusFile(e)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if err := json.Unmarshal(data, &blocks[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		blocks[i].Entry = e
	}
	return blocks, nil
}

func readCorpusFile(e CorpusEntry) ([]byte, error) {
	f, err := corpus.Open("corpus/" + e.Name() + ".json.gz")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(z)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != e.SHA256 {
		return nil, fmt.Errorf("checksum is %s, not %s", got, e.SHA256)
	}
	return data, nil
}
