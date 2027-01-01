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

import "encoding/binary"

// SchemaVersion identifies the key and value formats of a database. It changes
// whenever an existing database would be read differently.
const SchemaVersion = 1

// The first byte of a key says what it is. Heights are big-endian, so that
// scans run in height order.
//
//	00 ...                     this package: schema version and batch journal
//	01 type(1) id(32) part(4)  part of a block section or header, as received
//	                           from the network; see sections.go
//	02 id(32)                  header information, such as height and total difficulty
//	03 height(4) id(32)        every known header at a height, with an empty value
//	04 height(4)               id of the best chain's header at a height
//	05 name                    chain metadata, such as the best header's id
//	06 id(32)                  a header that can end a chain, because it has no children or
//	                           one was found invalid, with an empty value
//	10 name                    state metadata, such as the state version and digest
//	11 label(32)               node of the tree of unspent boxes
//	12 height(4) part(4)       part of what undoes the block at a height; see sections.go
const (
	metaPrefix       = 0x00
	sectionPrefix    = 0x01
	headerInfoPrefix = 0x02
	heightPrefix     = 0x03
	bestChainPrefix  = 0x04
	chainMetaPrefix  = 0x05
	chainTipPrefix   = 0x06
	stateMetaPrefix  = 0x10
	stateNodePrefix  = 0x11
	stateUndoPrefix  = 0x12
)

// SectionKey locates one part of a header or block section, which PutSection and
// GetSection split and join. typeID is its network object type.
func SectionKey(typeID byte, id [32]byte, part uint32) []byte {
	return binary.BigEndian.AppendUint32(sectionPrefixOf(typeID, id), part)
}

func sectionPrefixOf(typeID byte, id [32]byte) []byte {
	return append([]byte{sectionPrefix, typeID}, id[:]...)
}

// HeaderInfoKey locates what the node derived about a header.
func HeaderInfoKey(id [32]byte) []byte {
	return append([]byte{headerInfoPrefix}, id[:]...)
}

// HeightKey marks a header as known at a height.
func HeightKey(height uint32, id [32]byte) []byte {
	return append(HeightPrefix(height), id[:]...)
}

// HeightPrefix is the prefix of the HeightKey of every header at a height.
func HeightPrefix(height uint32) []byte {
	return binary.BigEndian.AppendUint32([]byte{heightPrefix}, height)
}

// BestChainKey locates the id of the best chain's header at a height.
func BestChainKey(height uint32) []byte {
	return binary.BigEndian.AppendUint32([]byte{bestChainPrefix}, height)
}

// ChainTipKey marks a header that can be the last valid one of a chain.
func ChainTipKey(id [32]byte) []byte {
	return append(ChainTipPrefix(), id[:]...)
}

// ChainTipPrefix is the prefix of every ChainTipKey.
func ChainTipPrefix() []byte { return []byte{chainTipPrefix} }

// ChainMetaKey locates a named value that describes the chain.
func ChainMetaKey(name string) []byte {
	return append([]byte{chainMetaPrefix}, name...)
}

// StateMetaKey locates a named value that describes the state.
func StateMetaKey(name string) []byte {
	return append([]byte{stateMetaPrefix}, name...)
}

// StateNodeKey locates a node of the tree of unspent boxes.
func StateNodeKey(label [32]byte) []byte {
	return append([]byte{stateNodePrefix}, label[:]...)
}

// StateUndoPrefix is the prefix of every key of StateUndo.
func StateUndoPrefix() []byte { return []byte{stateUndoPrefix} }

// StateUndo locates what undoes the block at a height, which PutParts and GetParts split
// and join.
func StateUndo(height uint32) []byte {
	return binary.BigEndian.AppendUint32(StateUndoPrefix(), height)
}
