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

package consensus

import (
	"encoding/binary"
	"errors"
	"math/big"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// ErrProofOfWork reports a header whose solution does not meet its difficulty.
var ErrProofOfWork = errors.New("invalid proof of work")

// powVersion1 is the block version with the first version of the proof of work.
const powVersion1 = 1

// CheckProofOfWork checks a header against the difficulty that it states.
func CheckProofOfWork(p params.PoW, h *sigma.Header) error {
	difficulty := DecodeCompact(h.NBits)
	if difficulty.Sign() <= 0 {
		return ErrProofOfWork
	}
	target := crypto.GroupOrder()
	target.Quo(target, difficulty)
	hit, err := ProofOfWorkHit(p, h)
	if err != nil {
		return err
	}
	if hit.Cmp(target) >= 0 {
		return ErrProofOfWork
	}
	if h.Version != powVersion1 {
		return nil
	}
	message, err := h.PowMessage()
	if err != nil {
		return err
	}
	solution := crypto.AutolykosSolution{
		PublicKey:  h.Pow.PublicKey,
		OneTimeKey: h.Pow.OneTimeKey,
		Nonce:      h.Pow.Nonce[:],
		Distance:   h.Pow.Distance,
	}
	if !solution.Verify(p.K, message[:], crypto.AutolykosTableSize(p.N, h.Version, h.Height)) {
		return ErrProofOfWork
	}
	return nil
}

// ProofOfWorkHit returns the number that has to be below the target of a header. The
// lower it is, the more work went into the header.
func ProofOfWorkHit(p params.PoW, h *sigma.Header) (*big.Int, error) {
	if h.Version == powVersion1 {
		return h.Pow.Distance, nil
	}
	message, err := h.PowMessage()
	if err != nil {
		return nil, err
	}
	height := binary.BigEndian.AppendUint32(nil, uint32(h.Height)) //nolint:gosec // never negative
	size := crypto.AutolykosTableSize(p.N, h.Version, h.Height)
	return crypto.AutolykosHit(p.K, message[:], h.Pow.Nonce[:], height, size), nil
}
