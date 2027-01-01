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
	"math"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/sigma"
)

const (
	// maxTransactions marks a block version. The number that follows the header
	// identifier is a version added to this one, or the number of transactions if it
	// is not higher.
	maxTransactions = 10_000_000

	// blockVersion6 is the first block version whose number selects the version of
	// the serializers.
	blockVersion6 = 4
)

// defaultVersion applies to transactions that are read without the version of a
// block, or in a block from before protocol version 6.0.
var defaultVersion = sigma.Version{Activated: 1, Tree: 1}

// testnetException is a block of the public testnet with a script of a version that
// did not exist. The reference node reads its transactions with the default version.
var testnetException = mustDigest("3f5a4acbdfd76a97f2fdf387559c2a67b4ea5f9e9bcf66ef079cde766c6e9398")

func mustDigest(s string) crypto.Digest {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return crypto.Digest(b)
}

// ScriptVersion returns the version for the transactions of a block. Block versions
// are signed, as in the reference node.
func ScriptVersion(blockVersion int8) sigma.Version {
	if blockVersion < blockVersion6 {
		return defaultVersion
	}
	v := byte(blockVersion - 1)
	return sigma.Version{Activated: v, Tree: v}
}

// BlockTransactions is the section of a block that holds its transactions.
type BlockTransactions struct {
	HeaderID     crypto.Digest
	BlockVersion int8
	Transactions []*Transaction
}

// ReadBlockTransactions reads the transactions of a block.
func ReadBlockTransactions(r *codec.Reader) (*BlockTransactions, error) {
	id, err := r.Bytes(crypto.DigestSize)
	if err != nil {
		return nil, err
	}
	b := &BlockTransactions{HeaderID: crypto.Digest(id), BlockVersion: 1}
	n, err := r.Uint31()
	if err != nil {
		return nil, err
	}
	if n > maxTransactions {
		b.BlockVersion = int8(n - maxTransactions) //nolint:gosec // truncated as in the reference node
		if n, err = r.Uint31(); err != nil {
			return nil, err
		}
	}
	if n == 0 {
		return nil, malformed("block without transactions")
	}
	version := b.scriptVersion()
	for range n {
		t, err := ReadTransaction(sigma.ContinueReader(r, version))
		if err != nil {
			return nil, err
		}
		b.Transactions = append(b.Transactions, t)
	}
	return b, nil
}

func (b *BlockTransactions) scriptVersion() sigma.Version {
	if b.HeaderID == testnetException {
		return defaultVersion
	}
	return ScriptVersion(b.BlockVersion)
}

// Write writes the transactions of a block.
func (b *BlockTransactions) Write(w *codec.Writer) error {
	w.Bytes(b.HeaderID[:])
	if b.BlockVersion > 1 {
		w.Uint32(maxTransactions + uint32(b.BlockVersion))
	}
	if len(b.Transactions) > math.MaxInt32 {
		return malformed("%d transactions", len(b.Transactions))
	}
	w.Uint64(uint64(len(b.Transactions)))
	for _, t := range b.Transactions {
		tw := sigma.NewWriter(ScriptVersion(b.BlockVersion))
		if err := t.Write(tw); err != nil {
			return err
		}
		w.Bytes(tw.Result())
	}
	return nil
}
