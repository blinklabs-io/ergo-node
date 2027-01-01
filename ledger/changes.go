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
	"bytes"
	"maps"
	"slices"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// BoxChanges is what transactions do to the set of unspent boxes. A box that one of them
// creates and a later one spends is not in it.
type BoxChanges struct {
	// Read has the data inputs in the order of the transactions.
	Read []crypto.Digest
	// Spent and Created are ordered by identifier.
	Spent   []crypto.Digest
	Created []*sigma.Box
}

// NewBoxChanges creates the set that consists of boxes.
func NewBoxChanges(boxes []*sigma.Box) *BoxChanges {
	created := map[crypto.Digest]*sigma.Box{}
	for _, b := range boxes {
		created[b.ID] = b
	}
	return &BoxChanges{Created: sortedValues(created)}
}

// Changes returns what the transactions do to the set of unspent boxes. It fails if two
// of them spend the same box.
func (b *BlockTransactions) Changes() (*BoxChanges, error) {
	version := b.scriptVersion()
	changes := &BoxChanges{}
	spent := map[crypto.Digest]bool{}
	created := map[crypto.Digest]*sigma.Box{}
	for _, t := range b.Transactions {
		changes.Read = append(changes.Read, t.DataInputs...)
		for _, in := range t.Inputs {
			if _, ok := created[in.BoxID]; ok {
				delete(created, in.BoxID)
				continue
			}
			if spent[in.BoxID] {
				return nil, malformed("transaction %x spends box %x again", t.ID, in.BoxID)
			}
			spent[in.BoxID] = true
		}
		for i := range t.Outputs {
			box, err := t.Box(uint16(i), version) //nolint:gosec // a transaction has fewer outputs
			if err != nil {
				return nil, err
			}
			created[box.ID] = box
		}
	}
	changes.Spent = slices.SortedFunc(maps.Keys(spent), compareDigests)
	changes.Created = sortedValues(created)
	return changes, nil
}

func compareDigests(a, b crypto.Digest) int { return bytes.Compare(a[:], b[:]) }

func sortedValues(boxes map[crypto.Digest]*sigma.Box) []*sigma.Box {
	sorted := make([]*sigma.Box, 0, len(boxes))
	for _, id := range slices.SortedFunc(maps.Keys(boxes), compareDigests) {
		sorted = append(sorted, boxes[id])
	}
	return sorted
}
