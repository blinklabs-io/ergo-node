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

package state

import (
	"encoding/binary"
	"errors"

	"github.com/blinklabs-io/ergo-node/avltree"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/storage"
)

var errMalformed = errors.New("malformed state record")

const versionSize = crypto.DigestSize + 4 + avltree.DigestSize

func encodeVersion(v Version) []byte {
	data := append(make([]byte, 0, versionSize), v.ID[:]...)
	data = binary.BigEndian.AppendUint32(data, uint32(v.Height)) //nolint:gosec // its bits
	return append(data, v.Digest[:]...)
}

func decodeVersion(data []byte) (Version, []byte, error) {
	if len(data) < versionSize {
		return Version{}, nil, errMalformed
	}
	return Version{
		ID:     crypto.Digest(data[:crypto.DigestSize]),
		Height: int32(binary.BigEndian.Uint32(data[crypto.DigestSize:])), //nolint:gosec // its bits
		Digest: Digest(data[crypto.DigestSize+4 : versionSize]),
	}, data[versionSize:], nil
}

// encodeUndo writes what Rollback needs to undo a block: the version before it, the number
// and the labels of the nodes that it added, and the nodes that it removed, each with its
// length.
func encodeUndo(before Version, added, removed []avltree.StoredNode) []byte {
	size := versionSize + 4 + len(added)*crypto.DigestSize
	for _, n := range removed {
		size += crypto.DigestSize + 4 + len(n.Data)
	}
	data := append(make([]byte, 0, size), encodeVersion(before)...)
	data = binary.BigEndian.AppendUint32(data, checkedLength(len(added)))
	for _, n := range added {
		data = append(data, n.Label[:]...)
	}
	for _, n := range removed {
		data = append(data, n.Label[:]...)
		data = binary.BigEndian.AppendUint32(data, checkedLength(len(n.Data)))
		data = append(data, n.Data...)
	}
	return data
}

// undo adds the reverse of a block to a batch and returns the version before it.
func undo(batch storage.Batch, data []byte) (Version, error) {
	before, data, err := decodeVersion(data)
	if err != nil {
		return Version{}, err
	}
	if len(data) < 4 {
		return Version{}, errMalformed
	}
	added := int64(binary.BigEndian.Uint32(data)) * crypto.DigestSize
	data = data[4:]
	if int64(len(data)) < added {
		return Version{}, errMalformed
	}
	for ; added > 0; added -= crypto.DigestSize {
		batch.Delete(storage.StateNodeKey(crypto.Digest(data[:crypto.DigestSize])))
		data = data[crypto.DigestSize:]
	}
	for len(data) > 0 {
		const header = crypto.DigestSize + 4
		if len(data) < header {
			return Version{}, errMalformed
		}
		label := crypto.Digest(data[:crypto.DigestSize])
		size := int64(binary.BigEndian.Uint32(data[crypto.DigestSize:]))
		if int64(len(data)-header) < size {
			return Version{}, errMalformed
		}
		batch.Put(storage.StateNodeKey(label), data[header:header+size])
		data = data[header+size:]
	}
	return before, nil
}
