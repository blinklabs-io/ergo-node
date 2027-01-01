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
package consensus

import (
	"fmt"
	"math/big"
	"time"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// GenesisHeight is the height of the first block.
const GenesisHeight = 1

// maxDriftBlocks is how many block intervals a timestamp may be in the future.
const maxDriftBlocks = 10

// HeaderRules checks headers. Votes depend on the voting epoch, so VotingState checks
// them.
type HeaderRules struct {
	Network *params.Network
	// Checkpoint is nil if any block may be at its height.
	Checkpoint *params.Checkpoint
	// KeepVersions is how many blocks below the best full block a parent must not be.
	KeepVersions int32
}

// HeaderContext is what the rules need to know about the chain.
type HeaderContext struct {
	// Parent is nil if the parent is not known, or is part of a block that was found
	// invalid. Genesis has none.
	Parent *ChainPoint
	// Ancestor returns an ancestor of the header.
	Ancestor func(height uint32) (ChainPoint, error)
	// ProofOfWork returns the result of CheckProofOfWork if the caller has started it
	// already. It can be nil.
	ProofOfWork func() error
	// Known is set if the header is already part of the chain.
	Known bool
	// FullHeight is the height of the best full block, or zero.
	FullHeight int32
	Now        time.Time
}

// Check returns a RuleError for the first rule that a header breaks, in the order of
// the reference node. Any other error comes from the context.
func (r *HeaderRules) Check(h *sigma.Header, c *HeaderContext) error {
	if h.Height == GenesisHeight {
		return r.checkGenesis(h, c)
	}
	parent := c.Parent
	if parent == nil {
		return violation(RuleParent, "unknown parent %x", h.ParentID)
	}
	// Timestamps are signed in the reference node.
	if int64(h.Timestamp) <= int64(parent.Timestamp) { //nolint:gosec // see above
		return violation(RuleTimestampOrder, "timestamp %d after %d", h.Timestamp, parent.Timestamp)
	}
	if int64(h.Height) != int64(parent.Height)+1 {
		return violation(RuleHeight, "height %d after %d", h.Height, parent.Height)
	}
	if err := r.checkProofOfWork(h, c); err != nil {
		return err
	}
	required, err := RequiredDifficulty(r.Network, *parent, c.Ancestor)
	if err != nil {
		return fmt.Errorf("required difficulty: %w", err)
	}
	if err := checkDifficulty(h, required); err != nil {
		return err
	}
	if int64(c.FullHeight)-int64(parent.Height) >= int64(r.KeepVersions) {
		return violation(RuleTooOld, "parent at height %d, best full block at %d", parent.Height, c.FullHeight)
	}
	if err := r.checkReceived(h, c); err != nil {
		return err
	}
	if p := r.Checkpoint; p != nil && int64(p.Height) == int64(h.Height) && crypto.Digest(p.BlockID) != h.ID {
		return violation(RuleCheckpoint, "header %x instead of %x", h.ID, p.BlockID)
	}
	return nil
}

func (r *HeaderRules) checkGenesis(h *sigma.Header, c *HeaderContext) error {
	if h.ParentID != (crypto.Digest{}) {
		return violation(RuleGenesisParent, "genesis has parent %x", h.ParentID)
	}
	if id := r.Network.GenesisID; id != nil && crypto.Digest(*id) != h.ID {
		return violation(RuleGenesisID, "genesis %x instead of %x", h.ID, *id)
	}
	if err := r.checkProofOfWork(h, c); err != nil {
		return err
	}
	if err := checkDifficulty(h, new(big.Int).SetBytes(r.Network.Difficulty.Initial)); err != nil {
		return err
	}
	// The reference node checks these two in the other order here.
	if c.Known {
		return alreadyApplied(h)
	}
	if c.FullHeight >= r.KeepVersions {
		return violation(RuleTooOld, "genesis, best full block at %d", c.FullHeight)
	}
	return r.checkReceived(h, c)
}

func (r *HeaderRules) checkProofOfWork(h *sigma.Header, c *HeaderContext) error {
	check := c.ProofOfWork
	if check == nil {
		check = func() error { return CheckProofOfWork(r.Network.PoW, h) }
	}
	if err := check(); err != nil {
		return &RuleError{Rule: RuleProofOfWork, Err: err}
	}
	return nil
}

// checkReceived checks what depends on when a header arrives.
func (r *HeaderRules) checkReceived(h *sigma.Header, c *HeaderContext) error {
	drift := r.Network.BlockInterval.Milliseconds() * maxDriftBlocks
	// The difference can wrap around, as in the reference node.
	if int64(h.Timestamp)-c.Now.UnixMilli() > drift { //nolint:gosec // see above
		return violation(RuleFutureTimestamp, "timestamp %d at %d", h.Timestamp, c.Now.UnixMilli())
	}
	if c.Known {
		return alreadyApplied(h)
	}
	return nil
}

func alreadyApplied(h *sigma.Header) error {
	return violation(RuleAlreadyApplied, "header %x is known", h.ID)
}

func checkDifficulty(h *sigma.Header, required *big.Int) error {
	if d := DecodeCompact(h.NBits); d.Cmp(required) != 0 {
		return violation(RuleDifficulty, "difficulty %d instead of %d", d, required)
	}
	return nil
}
