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

package params

// NanoErg is the number of nanoErg in one Erg.
const NanoErg = 1_000_000_000

// reduced returns what an amount is at a height if it loses OneEpochReduction in every
// epoch after the fixed rate period.
func (m *Monetary) reduced(amount uint64, height uint32) uint64 {
	if height < m.FixedRatePeriod {
		return amount
	}
	epochs := 1 + uint64((height-m.FixedRatePeriod)/m.EpochLength)
	return amount - min(amount, epochs*m.OneEpochReduction)
}

// BlockReward returns what a block releases, for its miner and the foundation.
func (m *Monetary) BlockReward(height uint32) uint64 { return m.reduced(m.FixedRate, height) }

// FoundationReward returns the part of BlockReward for the foundation.
func (m *Monetary) FoundationReward(height uint32) uint64 {
	if height >= m.FixedRatePeriod+2*m.EpochLength {
		return 0
	}
	return m.reduced(m.FoundersReward, height)
}

// MinerReward returns the part of BlockReward for the miner.
func (m *Monetary) MinerReward(height uint32) uint64 {
	return m.BlockReward(height) - m.FoundationReward(height)
}

// Supply returns what all blocks together release for miners and the foundation.
func (m *Monetary) Supply() (miners, foundation uint64) {
	for height := uint32(1); m.BlockReward(height) > 0; height++ {
		miners += m.MinerReward(height)
		foundation += m.FoundationReward(height)
	}
	return miners, foundation
}
