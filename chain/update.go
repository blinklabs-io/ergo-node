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
package chain

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/sigma"
	"github.com/blinklabs-io/ergo-node/storage"
)

// update collects changes to the chain. Its reads see them.
type update struct {
	view
	batch storage.Batch
	infos map[crypto.Digest]*HeaderInfo
	// bestIDs holds the changed part of the best chain. Nil removes a height.
	bestIDs map[uint32]*crypto.Digest
	tip     *HeaderInfo
	changed bool
}

func (c *Chain) begin() (*update, error) {
	s, err := c.db.Snapshot()
	if err != nil {
		return nil, err
	}
	u := &update{
		view:    view{s},
		batch:   c.db.NewBatch(),
		infos:   map[crypto.Digest]*HeaderInfo{},
		bestIDs: map[uint32]*crypto.Digest{},
	}
	if u.tip, err = u.best(); err != nil && !errors.Is(err, ErrNotFound) {
		s.Close()
		return nil, err
	}
	return u, nil
}

func (u *update) close() { u.snapshot.Close() }

func (u *update) commit() error {
	if !u.changed {
		return nil
	}
	for height, id := range u.bestIDs {
		if id == nil {
			u.batch.Delete(storage.BestChainKey(height))
		} else {
			u.batch.Put(storage.BestChainKey(height), id[:])
		}
	}
	key := storage.ChainMetaKey(bestHeaderName)
	if u.tip == nil {
		u.batch.Delete(key)
	} else {
		u.batch.Put(key, u.tip.ID[:])
	}
	return u.batch.Commit()
}

func (u *update) info(id crypto.Digest) (*HeaderInfo, error) {
	if i, ok := u.infos[id]; ok {
		return i, nil
	}
	i, err := u.view.info(id)
	if err == nil {
		u.infos[id] = i
	}
	return i, err
}

func (u *update) put(i *HeaderInfo) {
	u.changed = true
	u.infos[i.ID] = i
	u.batch.Put(storage.HeaderInfoKey(i.ID), i.encode())
}

func (u *update) bestID(height uint32) (crypto.Digest, error) {
	if id, ok := u.bestIDs[height]; ok {
		if id == nil {
			return crypto.Digest{}, ErrNotFound
		}
		return *id, nil
	}
	return u.view.bestID(height)
}

// onBestChain reports whether a header is part of the best chain.
func (u *update) onBestChain(i *HeaderInfo) (bool, error) {
	id, err := u.bestID(i.Height)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return id == i.ID, err
}

// ancestor returns the header at a height among the ancestors of a header. It follows
// parents only as far as the best chain.
func (u *update) ancestor(from *HeaderInfo, height uint32) (*HeaderInfo, error) {
	for i := from; ; {
		if i.Height == height {
			return i, nil
		}
		best, err := u.onBestChain(i)
		if err != nil {
			return nil, err
		}
		next := i.ParentID
		if best {
			if next, err = u.bestID(height); err != nil {
				return nil, err
			}
		}
		if i, err = u.info(next); err != nil {
			return nil, err
		}
	}
}

func (u *update) append(c *Chain, h *sigma.Header, proofOfWork func() error) error {
	_, err := u.info(h.ID)
	known := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	check := &consensus.HeaderContext{
		ProofOfWork: proofOfWork,
		Known:       known,
		FullHeight:  c.fullHeight(),
		Now:         c.now(),
	}
	total := new(big.Int)
	if h.Height != consensus.GenesisHeight {
		parent, err := u.info(h.ParentID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if parent != nil && !parent.Invalid {
			total.Set(parent.TotalDifficulty)
			check.Parent = &parent.ChainPoint
			check.Ancestor = func(height uint32) (consensus.ChainPoint, error) {
				i, err := u.ancestor(parent, height)
				if err != nil {
					return consensus.ChainPoint{}, err
				}
				return i.ChainPoint, nil
			}
		}
	}
	if err := c.rules.Check(h, check); err != nil {
		return err
	}

	w := new(codec.Writer)
	if err := ledger.WriteHeader(w, h); err != nil {
		return err
	}
	i := &HeaderInfo{
		ID:       h.ID,
		ParentID: h.ParentID,
		ChainPoint: consensus.ChainPoint{
			Height:    uint32(h.Height), //nolint:gosec // one more than the parent
			Timestamp: h.Timestamp,
			NBits:     h.NBits,
		},
		TotalDifficulty: total.Add(total, consensus.DecodeCompact(h.NBits)),
	}
	u.put(i)
	storage.PutSection(u.batch, byte(ledger.TypeHeader), h.ID, w.Result())
	u.batch.Put(storage.HeightKey(i.Height, h.ID), nil)
	u.batch.Delete(storage.ChainTipKey(h.ParentID))
	u.batch.Put(storage.ChainTipKey(h.ID), nil)
	// The first of two chains with the same difficulty stays the best.
	if u.tip != nil && i.TotalDifficulty.Cmp(u.tip.TotalDifficulty) <= 0 {
		return nil
	}
	return u.selectTip(i)
}

// selectTip makes a header the end of the best chain. Nil empties the chain.
func (u *update) selectTip(tip *HeaderInfo) error {
	old, height := uint32(0), uint32(0)
	if u.tip != nil {
		old = u.tip.Height
	}
	if tip != nil {
		height = tip.Height
	}
	for i := tip; i != nil; {
		best, err := u.onBestChain(i)
		if err != nil {
			return err
		}
		if best {
			break
		}
		u.bestIDs[i.Height] = &i.ID
		if i.Height == consensus.GenesisHeight {
			break
		}
		if i, err = u.info(i.ParentID); err != nil {
			return err
		}
	}
	// A chain can have more difficulty and fewer headers than the one before.
	for h := height + 1; h <= old; h++ {
		u.bestIDs[h] = nil
	}
	u.tip = tip
	return nil
}

func (u *update) invalidate(id crypto.Digest) error {
	root, err := u.info(id)
	if err != nil {
		return err
	}
	if root.Invalid {
		return nil
	}
	invalid := map[crypto.Digest]bool{}
	for level := []*HeaderInfo{root}; len(level) > 0; {
		for _, i := range level {
			invalid[i.ID] = true
			marked := *i
			marked.Invalid = true
			u.put(&marked)
		}
		if level, err = u.children(level); err != nil {
			return err
		}
	}
	if root.Height != consensus.GenesisHeight {
		u.batch.Put(storage.ChainTipKey(root.ParentID), nil)
	}
	if u.tip == nil || !invalid[u.tip.ID] {
		return nil
	}

	// The best of the other headers is a tip, which the parent of the invalid part has
	// just become. The reference node takes the highest one, whatever its difficulty.
	var best *HeaderInfo
	consider := func(id crypto.Digest) error {
		i, err := u.info(id)
		if err == nil && !i.Invalid && (best == nil || i.TotalDifficulty.Cmp(best.TotalDifficulty) > 0) {
			best = i
		}
		return err
	}
	if root.Height != consensus.GenesisHeight {
		if err := consider(root.ParentID); err != nil {
			return err
		}
	}
	prefix := storage.ChainTipPrefix()
	for e, err := range u.snapshot.Scan(storage.Range{Prefix: prefix}) {
		if err != nil {
			return err
		}
		if err := consider(crypto.Digest(e.Key[len(prefix):])); err != nil {
			return err
		}
	}
	return u.selectTip(best)
}

// children returns the headers whose parents are in a list of headers of one height.
func (u *update) children(parents []*HeaderInfo) ([]*HeaderInfo, error) {
	ids := map[crypto.Digest]bool{}
	for _, p := range parents {
		ids[p.ID] = true
	}
	var children []*HeaderInfo
	prefix := storage.HeightPrefix(parents[0].Height + 1)
	for e, err := range u.snapshot.Scan(storage.Range{Prefix: prefix}) {
		if err != nil {
			return nil, err
		}
		i, err := u.info(crypto.Digest(e.Key[len(prefix):]))
		if err != nil {
			return nil, fmt.Errorf("height index: %w", err)
		}
		if ids[i.ParentID] {
			children = append(children, i)
		}
	}
	return children, nil
}
