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

package crypto

import (
	"encoding/binary"
	"hash"
	"math/big"

	"golang.org/x/crypto/blake2b"
)

// The table of version 2 of the proof of work grows by 5% at regular heights.
const (
	tableGrowthStart  = 600 * 1024
	tableGrowthPeriod = 50 * 1024
	tableGrowthEnd    = 4_198_400
)

const (
	autolykosVersion1 = 1
	indexSize         = 4
	paddingSize       = 8 * 1024
)

// autolykosPadding makes every hash of a table element slow to calculate. It holds
// the numbers from 0 to 1023, which take 8 bytes each.
var autolykosPadding = func() []byte {
	out := make([]byte, 0, paddingSize)
	for i := range uint64(paddingSize / 8) {
		out = binary.BigEndian.AppendUint64(out, i)
	}
	return out
}()

// AutolykosTableSize returns the number of table elements at a height. The table
// has 2 to the power of n elements at first. Version is that of the block.
func AutolykosTableSize(n int, version int8, height int32) uint32 {
	size := uint32(1) << n
	height = min(height, tableGrowthEnd)
	if version == autolykosVersion1 || height < tableGrowthStart {
		return size
	}
	for range (height-tableGrowthStart)/tableGrowthPeriod + 1 {
		size = size / 100 * 105
	}
	return size
}

// AutolykosHit returns the number that version 2 of the proof of work compares with
// its target. It is the hash of a sum of k table elements, which message and nonce
// select. The elements depend on height, which blocks encode in 4 bytes.
func AutolykosHit(k int, message, nonce, height []byte, tableSize uint32) *big.Int {
	h := newAutolykosHash()
	first := Blake2b256(message, nonce)
	index := binary.BigEndian.Uint64(first[DigestSize-8:]) % uint64(tableSize)
	seed := h.element(uint32(index), height) //nolint:gosec // below the table size
	sum := new(big.Int)
	var element big.Int
	for _, i := range autolykosIndexes(k, tableSize, seed, message, nonce) {
		sum.Add(sum, element.SetBytes(h.element(i, height)))
	}
	hit := Blake2b256(sum.FillBytes(make([]byte, DigestSize)))
	return new(big.Int).SetBytes(hit[:])
}

// AutolykosSolution is a solution of version 1 of the proof of work.
type AutolykosSolution struct {
	PublicKey  Point
	OneTimeKey Point
	Nonce      []byte
	Distance   *big.Int
}

// Verify reports whether the solution belongs to message. The caller compares the
// distance with the target.
func (s *AutolykosSolution) Verify(k int, message []byte, tableSize uint32) bool {
	if s.PublicKey.IsIdentity() || s.OneTimeKey.IsIdentity() {
		return false
	}
	h := newAutolykosHash()
	sum := new(big.Int)
	for _, i := range autolykosIndexes(k, tableSize, message, s.Nonce) {
		sum.Add(sum, h.elementV1(i, message, s))
	}
	left := s.OneTimeKey.Exponentiate(sum)
	return left == Generator().Exponentiate(s.Distance).Multiply(s.PublicKey)
}

// autolykosIndexes selects k table elements. Each index comes from 4 bytes of the
// hash of seed, which overlap and continue at its start.
func autolykosIndexes(k int, tableSize uint32, seed ...[]byte) []uint32 {
	digest := Blake2b256(seed...)
	extended := append(digest[:], digest[:indexSize-1]...)
	indexes := make([]uint32, k)
	for i := range indexes {
		indexes[i] = binary.BigEndian.Uint32(extended[i:]) % tableSize
	}
	return indexes
}

// autolykosHash hashes table elements without allocating for each.
type autolykosHash struct {
	hash.Hash
	index [indexSize]byte
	out   [DigestSize]byte
}

func newAutolykosHash() *autolykosHash {
	h, err := blake2b.New256(nil)
	if err != nil {
		panic(err) // only a key can be refused, and there is none
	}
	return &autolykosHash{Hash: h}
}

func (h *autolykosHash) start(index uint32) {
	h.Reset()
	binary.BigEndian.PutUint32(h.index[:], index)
	h.Write(h.index[:])
}

// element returns an element of version 2, which is valid until the next call.
func (h *autolykosHash) element(index uint32, height []byte) []byte {
	h.start(index)
	h.Write(height)
	h.Write(autolykosPadding)
	return h.Sum(h.out[:0])[1:]
}

func (h *autolykosHash) elementV1(index uint32, message []byte, s *AutolykosSolution) *big.Int {
	pk, w := s.PublicKey.Encode(), s.OneTimeKey.Encode()
	h.start(index)
	h.Write(autolykosPadding)
	h.Write(pk[:])
	h.Write(message)
	h.Write(w[:])
	digest := Digest(h.Sum(h.out[:0]))
	// Hashes that are not below the group order would favor small elements.
	element, order := new(big.Int).SetBytes(digest[:]), GroupOrder()
	for element.Cmp(order) >= 0 {
		digest = Blake2b256(digest[:])
		element.SetBytes(digest[:])
	}
	return element
}
