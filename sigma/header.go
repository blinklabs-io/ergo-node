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

package sigma

import (
	"encoding/binary"
	"math"
	"math/big"

	"github.com/blinklabs-io/ergo-node/crypto"
)

const (
	headerVersion1 = 1
	// headerVersion6 is the last version whose extra fields are discarded.
	headerVersion6 = 4

	stateRootSize = crypto.DigestSize + 1
	nonceSize     = 8
)

// PowSolution is the solution of a header's proof of work.
type PowSolution struct {
	PublicKey crypto.Point
	Nonce     [nonceSize]byte
	// OneTimeKey and Distance belong to version 1 of the proof of work. Later
	// versions leave them at the generator and zero.
	OneTimeKey crypto.Point
	Distance   *big.Int
}

// Header is a block header.
type Header struct {
	// Version is signed as in the reference node, where versions above 127 are
	// negative.
	Version          int8
	ParentID         crypto.Digest
	ADProofsRoot     crypto.Digest
	TransactionsRoot crypto.Digest
	// StateRoot is the digest of the state tree followed by its height.
	StateRoot     [stateRootSize]byte
	Timestamp     uint64
	ExtensionRoot crypto.Digest
	NBits         uint32
	Height        int32
	Votes         [3]byte
	// Unparsed holds fields added after version 4.
	Unparsed []byte
	Pow      PowSolution
	// ID is the hash of the header.
	ID crypto.Digest
}

// Header reads a header that is a value in a script. Its identifier is the hash of
// the bytes that it is read from.
func (r *Reader) Header() (*Header, error) {
	start := r.Position()
	h, err := r.header()
	if err != nil {
		return nil, err
	}
	if !fitsBigInt(h.Pow.Distance) {
		return nil, malformed("proof of work distance of %d bits", h.Pow.Distance.BitLen())
	}
	data, err := r.since(start)
	h.ID = crypto.Blake2b256(data)
	return h, err
}

// BlockHeader reads the header of a block. Its identifier is the hash of the header
// when it is written again, which can differ from the bytes that it is read from.
func (r *Reader) BlockHeader() (*Header, error) {
	h, err := r.header()
	if err != nil {
		return nil, err
	}
	w := NewWriter(r.version)
	err = w.BlockHeader(h)
	h.ID = crypto.Blake2b256(w.Result())
	return h, err
}

func (r *Reader) header() (*Header, error) {
	h := new(Header)
	version, err := r.Byte()
	if err != nil {
		return nil, err
	}
	h.Version = int8(version) //nolint:gosec // signed in the reference node
	for _, field := range [][]byte{h.ParentID[:], h.ADProofsRoot[:], h.TransactionsRoot[:], h.StateRoot[:]} {
		if err := r.fill(field); err != nil {
			return nil, err
		}
	}
	if h.Timestamp, err = r.Uint64(); err != nil {
		return nil, err
	}
	if err := r.fill(h.ExtensionRoot[:]); err != nil {
		return nil, err
	}
	var nBits [4]byte
	if err := r.fill(nBits[:]); err != nil {
		return nil, err
	}
	h.NBits = binary.BigEndian.Uint32(nBits[:])
	if h.Height, err = r.Uint31(); err != nil {
		return nil, err
	}
	if err := r.fill(h.Votes[:]); err != nil {
		return nil, err
	}
	if h.Version > headerVersion1 {
		n, err := r.Byte()
		if err != nil {
			return nil, err
		}
		if h.Version > headerVersion6 {
			if h.Unparsed, err = r.Bytes(int(n)); err != nil {
				return nil, err
			}
		}
	}
	h.Pow, err = r.powSolution(h.Version)
	return h, err
}

func (r *Reader) powSolution(version int8) (PowSolution, error) {
	s := PowSolution{OneTimeKey: crypto.Generator(), Distance: new(big.Int)}
	var err error
	if s.PublicKey, err = crypto.ReadPoint(r.Reader); err != nil {
		return s, err
	}
	if version == headerVersion1 {
		if s.OneTimeKey, err = crypto.ReadPoint(r.Reader); err != nil {
			return s, err
		}
	}
	if err := r.fill(s.Nonce[:]); err != nil || version != headerVersion1 {
		return s, err
	}
	n, err := r.Byte()
	if err != nil {
		return s, err
	}
	distance, err := r.Bytes(int(n))
	if err != nil {
		return s, err
	}
	s.Distance.SetBytes(distance)
	return s, nil
}

// fill reads bytes into dst.
func (r *Reader) fill(dst []byte) error {
	b, err := r.Bytes(len(dst))
	copy(dst, b)
	return err
}

// since returns the bytes read since a position.
func (r *Reader) since(start int) ([]byte, error) {
	end := r.Position()
	if err := r.Seek(start); err != nil {
		return nil, err
	}
	return r.Bytes(end - start)
}

// Header writes a header that is a value in a script.
func (w *Writer) Header(h *Header) error { return w.header(h, nil) }

// BlockHeader writes the header of a block. It differs in a proof of work distance of
// zero, which takes one byte here and none in a script.
func (w *Writer) BlockHeader(h *Header) error { return w.header(h, []byte{0}) }

func (w *Writer) header(h *Header, zeroDistance []byte) error {
	if err := w.headerFields(h); err != nil {
		return err
	}
	w.point(h.Pow.PublicKey)
	if h.Version != headerVersion1 {
		w.Bytes(h.Pow.Nonce[:])
		return nil
	}
	w.point(h.Pow.OneTimeKey)
	w.Bytes(h.Pow.Nonce[:])
	distance := h.Pow.Distance.Bytes()
	if len(distance) == 0 {
		distance = zeroDistance
	}
	if len(distance) > math.MaxUint8 {
		return malformed("proof of work distance of %d bytes", len(distance))
	}
	w.count8(len(distance))
	w.Bytes(distance)
	return nil
}

// PowMessage returns the message that the proof of work is about. It is the hash of
// the header without the solution.
func (h *Header) PowMessage() (crypto.Digest, error) {
	w := NewWriter(Version{})
	err := w.headerFields(h)
	return crypto.Blake2b256(w.Result()), err
}

func (w *Writer) headerFields(h *Header) error {
	if h.Height < 0 {
		return malformed("height %d", h.Height)
	}
	w.int8(h.Version)
	w.Bytes(h.ParentID[:])
	w.Bytes(h.ADProofsRoot[:])
	w.Bytes(h.TransactionsRoot[:])
	w.Bytes(h.StateRoot[:])
	w.Uint64(h.Timestamp)
	w.Bytes(h.ExtensionRoot[:])
	w.Bytes(binary.BigEndian.AppendUint32(nil, h.NBits))
	w.Uint32(uint32(h.Height))
	w.Bytes(h.Votes[:])
	if h.Version > headerVersion1 {
		if len(h.Unparsed) > math.MaxUint8 {
			return malformed("%d bytes of extra header fields", len(h.Unparsed))
		}
		w.count8(len(h.Unparsed))
		w.Bytes(h.Unparsed)
	}
	return nil
}
