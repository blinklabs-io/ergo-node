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

package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// A section can be larger than MaxValueSize, so it is stored in parts. The first
// part starts with the number of parts, so that parts left over from a longer
// section with the same key are not read.
const (
	sectionPartSize   = 512 << 10
	sectionHeaderSize = 4
)

// PutSection adds a header or block section to a batch, replacing any earlier
// one. It keeps no reference to data.
func PutSection(b Batch, typeID byte, id [32]byte, data []byte) {
	PutParts(b, sectionPrefixOf(typeID, id), data)
}

// PutParts adds data of any size to a batch, replacing any earlier data with the same
// prefix. Keys are the prefix and the number of a part. It keeps no reference to data.
func PutParts(b Batch, prefix, data []byte) {
	parts := max(1, (len(data)+sectionPartSize-1)/sectionPartSize)
	for n := range parts {
		part := data[n*sectionPartSize : min((n+1)*sectionPartSize, len(data))]
		var value []byte
		if n == 0 {
			value = make([]byte, 0, sectionHeaderSize+len(part))
			value = binary.BigEndian.AppendUint32(value, uint32(parts)) //nolint:gosec // 2^32 parts do not fit in memory
		}
		b.Put(partKey(prefix, uint32(n)), append(value, part...)) //nolint:gosec // less than parts
	}
}

// GetSection returns a stored header or block section, or ErrNotFound.
func GetSection(s Snapshot, typeID byte, id [32]byte) ([]byte, error) {
	return GetParts(s, sectionPrefixOf(typeID, id))
}

// GetParts returns the data that PutParts stored, or ErrNotFound.
func GetParts(s Snapshot, prefix []byte) ([]byte, error) {
	first, err := s.Get(partKey(prefix, 0))
	if err != nil {
		return nil, err
	}
	if len(first) < sectionHeaderSize {
		return nil, fmt.Errorf("%x: malformed first part", prefix)
	}
	parts := binary.BigEndian.Uint32(first)
	data := first[sectionHeaderSize:]
	for n := uint32(1); n < parts; n++ {
		part, err := s.Get(partKey(prefix, n))
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%x: part %d of %d is missing", prefix, n, parts)
		}
		if err != nil {
			return nil, err
		}
		data = append(data, part...)
	}
	return data, nil
}

// DeleteSection adds the removal of every part found in s to a batch.
func DeleteSection(s Snapshot, b Batch, typeID byte, id [32]byte) error {
	return DeleteAll(s, b, sectionPrefixOf(typeID, id))
}

func partKey(prefix []byte, n uint32) []byte {
	return binary.BigEndian.AppendUint32(slices.Clone(prefix), n)
}

// DeleteAll adds the removal of every key in s with a prefix to a batch.
func DeleteAll(s Snapshot, b Batch, prefix []byte) error {
	for e, err := range s.Scan(Range{Prefix: prefix}) {
		if err != nil {
			return err
		}
		b.Delete(append([]byte(nil), e.Key...))
	}
	return nil
}
