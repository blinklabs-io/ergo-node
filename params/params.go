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

// Package params holds the consensus and network parameters of each Ergo
// network. The tests compare them with the values of the reference node.
package params

import (
	"errors"
	"fmt"
	"time"
)

// Heights at which the reference node starts to enforce a rule on every
// network, without a block version change.
const (
	// DataInputsUniqueHeight is where a transaction may no longer repeat a
	// data input.
	DataInputsUniqueHeight = 1_885_000
	// RentDistinctOutputsHeight is where each storage rent claim in a
	// transaction must have its own output.
	RentDistinctOutputsHeight = 1_885_000
)

// ErrUnknownNetwork reports a network name that has no parameters.
var ErrUnknownNetwork = errors.New("unknown network")

// ID is a 32-byte block or token identifier.
type ID [32]byte

// Network is the full parameter set of one network.
type Network struct {
	Name            string
	ProtocolVersion uint8
	AddressPrefix   uint8
	Magic           [4]byte
	BlockInterval   time.Duration

	// GenesisID is nil when the network does not fix its genesis block.
	GenesisID          *ID
	GenesisStateDigest [33]byte
	NoPremineProof     []string
	FounderKeys        [][33]byte

	PoW        PoW
	Difficulty Difficulty
	Version2   Version2
	Voting     Voting
	Monetary   Monetary
	Reemission Reemission

	// SnapshotInterval is the number of blocks between UTXO set snapshots.
	SnapshotInterval uint32

	// P2PAddress and APIAddress are the default listen addresses.
	P2PAddress string
	APIAddress string
	KnownPeers []string
	// Checkpoint is the reference node's default. It is nil when there is none.
	Checkpoint *Checkpoint
}

// PoW holds the Autolykos parameters.
type PoW struct {
	K int
	N int
}

// Difficulty holds the difficulty adjustment parameters. Initial is the
// big-endian difficulty of the first epoch.
type Difficulty struct {
	Initial     []byte
	EpochLength uint32
	LastEpochs  int
	// EIP37ActivationHeight and EIP37EpochLength are zero on networks that do
	// not use the EIP-37 adjustment.
	EIP37ActivationHeight uint32
	EIP37EpochLength      uint32
}

// Version2 describes the height-triggered switch to block version 2.
type Version2 struct {
	ActivationHeight uint32
	// Difficulty is the big-endian difficulty set at activation.
	Difficulty []byte
}

// Voting holds the voting epoch parameters. SoftForkEpochs and
// ActivationEpochs count voting epochs.
type Voting struct {
	EpochLength      uint32
	SoftForkEpochs   uint32
	ActivationEpochs uint32
	// InitialBlockVersion is the block version of the first epoch.
	InitialBlockVersion uint8
	// InitialDisabledRules are the validation rules that the first epoch proposes to
	// disable.
	InitialDisabledRules []uint16
}

// Monetary holds the emission schedule. Amounts are in nanoErg, periods in
// blocks.
type Monetary struct {
	FixedRatePeriod   uint32
	FixedRate         uint64
	FoundersReward    uint64
	EpochLength       uint32
	OneEpochReduction uint64
	MinerRewardDelay  uint32
}

// Reemission holds the EIP-27 parameters. The identifiers are nil on networks
// without re-emission.
type Reemission struct {
	EmissionNFT      *ID
	Token            *ID
	NFT              *ID
	ActivationHeight uint32
	StartHeight      uint32
	InjectionBox     []byte
}

// Checkpoint is a block whose ancestors are accepted without script validation.
type Checkpoint struct {
	Height  uint32
	BlockID ID
}

// ByName returns the parameters of the network called name.
func ByName(name string) (*Network, error) {
	switch name {
	case "mainnet":
		return Mainnet(), nil
	case "testnet":
		return Testnet(), nil
	case "devnet":
		return Devnet(), nil
	default:
		return nil, fmt.Errorf(
			"%w %q: use mainnet, testnet or devnet",
			ErrUnknownNetwork,
			name,
		)
	}
}
