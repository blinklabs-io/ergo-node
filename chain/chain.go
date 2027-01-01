// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
// Package chain keeps the headers that the node knows and selects the best chain among
// them.
package chain

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/storage"
)

// ErrNotFound reports a header that is not part of the chain.
var ErrNotFound = errors.New("header not found")

const bestHeaderName = "best header"

// HeaderInfo is what the node derived about a header.
type HeaderInfo struct {
	ID       crypto.Digest
	ParentID crypto.Digest
	consensus.ChainPoint
	// TotalDifficulty is the sum of the difficulties up to the header.
	TotalDifficulty *big.Int
	// Invalid is set if the block or one of its ancestors was found invalid.
	Invalid bool
}

const headerInfoSize = 1 + 4 + 8 + 4 + crypto.DigestSize

func (i *HeaderInfo) encode() []byte {
	b := make([]byte, 0, headerInfoSize+16)
	if i.Invalid {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	b = binary.BigEndian.AppendUint32(b, i.Height)
	b = binary.BigEndian.AppendUint64(b, i.Timestamp)
	b = binary.BigEndian.AppendUint32(b, i.NBits)
	b = append(b, i.ParentID[:]...)
	return append(b, i.TotalDifficulty.Bytes()...)
}

func decodeHeaderInfo(id crypto.Digest, b []byte) (*HeaderInfo, error) {
	if len(b) < headerInfoSize {
		return nil, fmt.Errorf("header %x: malformed information", id)
	}
	return &HeaderInfo{
		ID:       id,
		ParentID: crypto.Digest(b[17:headerInfoSize]),
		ChainPoint: consensus.ChainPoint{
			Height:    binary.BigEndian.Uint32(b[1:]),
			Timestamp: binary.BigEndian.Uint64(b[5:]),
			NBits:     binary.BigEndian.Uint32(b[13:]),
		},
		TotalDifficulty: new(big.Int).SetBytes(b[headerInfoSize:]),
		Invalid:         b[0] != 0,
	}, nil
}

// Options configure a chain.
type Options struct {
	Network *params.Network
	// Checkpoint is nil if there is none.
	Checkpoint *params.Checkpoint
	// KeepVersions is how deep a fork may start below the best full block.
	KeepVersions int32
	// FullHeight returns the height of the best full block. Nil means that there is
	// none.
	FullHeight func() int32
	// Now is time.Now if it is nil.
	Now func() time.Time
}

// Chain is the tree of known headers. Its methods are safe for concurrent use.
type Chain struct {
	db         storage.DB
	rules      consensus.HeaderRules
	fullHeight func() int32
	now        func() time.Time
	// write is held while the chain changes.
	write sync.Mutex
}

// New returns the chain in a database, which can be empty.
func New(db storage.DB, o Options) *Chain {
	c := &Chain{
		db:         db,
		rules:      consensus.HeaderRules{Network: o.Network, Checkpoint: o.Checkpoint, KeepVersions: o.KeepVersions},
		fullHeight: o.FullHeight,
		now:        o.Now,
	}
	if c.fullHeight == nil {
		c.fullHeight = func() int32 { return 0 }
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

// Append validates headers and adds them, each after its parent. The headers must come
// from ledger.ReadHeader, which derives their identifiers. It stops at the first
// header that it rejects, and returns how many it added before that one. A
// consensus.RuleError says why a header is rejected. After any other error, no header
// was added.
func (c *Chain) Append(headers ...*sigma.Header) (int, error) {
	c.write.Lock()
	defer c.write.Unlock()
	u, err := c.begin()
	if err != nil {
		return 0, err
	}
	defer u.close()
	work, err := u.startProofsOfWork(c.rules.Network.PoW, headers)
	if err != nil {
		return 0, err
	}
	defer work.stop()
	for i, h := range headers {
		err := u.append(c, h, work.result(i))
		if err == nil {
			continue
		}
		var rejected *consensus.RuleError
		if !errors.As(err, &rejected) {
			return 0, fmt.Errorf("header %x: %w", h.ID, err)
		}
		if commitErr := u.commit(); commitErr != nil {
			return 0, commitErr
		}
		return i, fmt.Errorf("header %x: %w", h.ID, err)
	}
	if err := u.commit(); err != nil {
		return 0, err
	}
	return len(headers), nil
}

// Invalidate marks a header and its descendants as part of invalid blocks, and selects
// the best chain among the other headers.
func (c *Chain) Invalidate(id crypto.Digest) error {
	c.write.Lock()
	defer c.write.Unlock()
	u, err := c.begin()
	if err != nil {
		return err
	}
	defer u.close()
	if err := u.invalidate(id); err != nil {
		return err
	}
	return u.commit()
}

// Best returns the last header of the best chain, or ErrNotFound if there is none.
func (c *Chain) Best() (*HeaderInfo, error) {
	return read(c, func(v view) (*HeaderInfo, error) { return v.best() })
}

// Info returns what is known about a header, or ErrNotFound.
func (c *Chain) Info(id crypto.Digest) (*HeaderInfo, error) {
	return read(c, func(v view) (*HeaderInfo, error) { return v.info(id) })
}

// BestID returns the header of the best chain at a height, or ErrNotFound.
func (c *Chain) BestID(height uint32) (crypto.Digest, error) {
	return read(c, func(v view) (crypto.Digest, error) { return v.bestID(height) })
}

// Header returns a header, or ErrNotFound.
func (c *Chain) Header(id crypto.Digest) (*sigma.Header, error) {
	data, err := read(c, func(v view) ([]byte, error) {
		return storage.GetSection(v.snapshot, byte(ledger.TypeHeader), id)
	})
	if err != nil {
		return nil, notFound(err, id)
	}
	return ledger.ReadHeader(codec.NewReader(data))
}

// read runs a query on a consistent view of the chain.
func read[T any](c *Chain, query func(view) (T, error)) (T, error) {
	s, err := c.db.Snapshot()
	if err != nil {
		var zero T
		return zero, err
	}
	defer s.Close()
	return query(view{s})
}

func notFound(err error, id crypto.Digest) error {
	if errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("%w: %x", ErrNotFound, id)
	}
	return err
}

// view reads the chain from a snapshot.
type view struct{ snapshot storage.Snapshot }

func (v view) info(id crypto.Digest) (*HeaderInfo, error) {
	data, err := v.snapshot.Get(storage.HeaderInfoKey(id))
	if err != nil {
		return nil, notFound(err, id)
	}
	return decodeHeaderInfo(id, data)
}

func (v view) best() (*HeaderInfo, error) {
	id, err := v.id(storage.ChainMetaKey(bestHeaderName))
	if err != nil {
		return nil, err
	}
	return v.info(id)
}

func (v view) bestID(height uint32) (crypto.Digest, error) {
	return v.id(storage.BestChainKey(height))
}

func (v view) id(key []byte) (crypto.Digest, error) {
	data, err := v.snapshot.Get(key)
	if errors.Is(err, storage.ErrNotFound) {
		return crypto.Digest{}, ErrNotFound
	}
	if err != nil {
		return crypto.Digest{}, err
	}
	if len(data) != crypto.DigestSize {
		return crypto.Digest{}, fmt.Errorf("identifier of %d bytes", len(data))
	}
	return crypto.Digest(data), nil
}
