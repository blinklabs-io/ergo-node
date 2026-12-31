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

import (
	"encoding/hex"
	"math"
	"time"
)

// Mainnet returns the parameters of the main network.
func Mainnet() *Network {
	return &Network{
		Name:            "mainnet",
		ProtocolVersion: 4,
		AddressPrefix:   0,
		Magic:           [4]byte{1, 0, 2, 4},
		BlockInterval:   2 * time.Minute,
		GenesisID:       mustID("b0244dfc267baca974a4caee06120321562784303a8a688976ae56170e4d175b"),
		GenesisStateDigest: [33]byte(mustHex("a5df145d41ab15a01e0cd3ffbab046f0d029e5412293072ad0f5827428589b93" +
			"02")),
		NoPremineProof: []string{
			"00000000000000000014c2e2e7e33d51ae7e66f6ccb6942c3437127b36c33747",
			"0xd07a97293468d9132c5a2adab2e52a23009e6798608e47b0d2623c7e3e923463",
			"Brexit: both Tory sides play down risk of no-deal after business alarm",
			"述评：平衡、持续、包容——新时代应对全球化挑战的中国之道", //nolint:gosmopolitan // consensus text
			"Дивиденды ЧТПЗ вырастут на 33% на акцию",
		},
		FounderKeys: founderKeys(),
		PoW:         PoW{K: 32, N: 26},
		Difficulty: Difficulty{
			Initial:               mustHex("011765000000"),
			EpochLength:           1_024,
			LastEpochs:            8,
			EIP37ActivationHeight: 844_673,
			EIP37EpochLength:      128,
		},
		Version2: Version2{
			ActivationHeight: 417_792,
			Difficulty:       mustHex("6f98d5000000"),
		},
		Voting: Voting{
			EpochLength:         1_024,
			SoftForkEpochs:      32,
			ActivationEpochs:    32,
			InitialBlockVersion: 1,
		},
		Monetary: monetary(),
		Reemission: Reemission{
			EmissionNFT:      mustID("20fa2bf23962cdf51b07722d6237c0c7b8a44f78856c0f7ec308dc1ef1a92a51"),
			Token:            mustID("d9a2cc8a09abfaed87afacfbb7daee79a6b26f10c6613fc13d3f3953e5521d1a"),
			NFT:              mustID("d3feeffa87f2df63a7a15b4905e618ae3ce4c69a7975f171bd314d0b877927b8"),
			ActivationHeight: 777_217,
			StartHeight:      2_080_800,
			InjectionBox: mustHex("80a8d6b9071003040005808098f4e9b5ca6a0402d1ed91c1b2a4730000730193" +
				"c5a7c5b2a47302008f9e2d0220fa2bf23962cdf51b07722d6237c0c7b8a44f78" +
				"856c0f7ec308dc1ef1a92a5101d9a2cc8a09abfaed87afacfbb7daee79a6b26f" +
				"10c6613fc13d3f3953e5521d1a808088fccdbcc32300fca71b8b95f6ad14ce60" +
				"0a126c8842334d40d35f8754176c4cda2c95219f19f700"),
		},
		SnapshotInterval: 52_224,
		P2PAddress:       "0.0.0.0:9030",
		APIAddress:       "0.0.0.0:9053",
		KnownPeers: []string{
			"213.239.193.208:9030",
			"159.65.11.55:9030",
			"165.227.26.175:9030",
			"159.89.116.15:9030",
			"136.244.110.145:9030",
			"94.130.108.35:9030",
			"51.75.147.1:9020",
			"221.165.214.185:9030",
			"217.182.197.196:9030",
			"173.212.220.9:9030",
			"176.9.65.58:9130",
			"213.152.106.56:9030",
			"[2001:41d0:700:6662:0:0:0:0]:29031",
		},
		Checkpoint: &Checkpoint{
			Height:  1_231_454,
			BlockID: *mustID("ca5aa96a2d560f49cd5652eae4b9e16bbf410ee32365313dc16544ee5fda1e6d"),
		},
	}
}

// Testnet returns the parameters of the public test network.
func Testnet() *Network {
	return &Network{
		Name:            "testnet",
		ProtocolVersion: 4,
		AddressPrefix:   16,
		Magic:           [4]byte{2, 3, 2, 3},
		BlockInterval:   45 * time.Second,
		GenesisStateDigest: [33]byte(mustHex("cb63aa99a3060f341781d8662b58bf18b9ad258db4fe88d09f8f71cb668cad45" +
			"02")),
		NoPremineProof: testNoPremineProof(),
		FounderKeys:    founderKeys(),
		PoW:            PoW{K: 32, N: 26},
		Difficulty: Difficulty{
			Initial:     mustHex("01"),
			EpochLength: 128,
			LastEpochs:  8,
		},
		// The reference node disables the height-triggered switch here.
		Version2: Version2{
			ActivationHeight: math.MaxInt32,
			Difficulty:       mustHex("20"),
		},
		Voting: Voting{
			EpochLength:          128,
			SoftForkEpochs:       32,
			ActivationEpochs:     32,
			InitialBlockVersion:  4,
			InitialDisabledRules: []uint16{215, 409},
		},
		Monetary: monetary(),
		Reemission: Reemission{
			ActivationHeight: 100_000_001,
			StartHeight:      1_860_400,
		},
		SnapshotInterval: 52_224,
		P2PAddress:       "0.0.0.0:9023",
		APIAddress:       "0.0.0.0:9052",
		KnownPeers: []string{
			"213.239.193.208:9023",
			"168.138.185.215:9023",
			"192.234.196.165:9023",
		},
	}
}

// Devnet returns the parameters of a local development network.
func Devnet() *Network {
	return &Network{
		Name:            "devnet",
		ProtocolVersion: 4,
		AddressPrefix:   16,
		Magic:           [4]byte{2, 2, 4, 4},
		BlockInterval:   100 * time.Millisecond,
		GenesisStateDigest: [33]byte(mustHex("cb63aa99a3060f341781d8662b58bf18b9ad258db4fe88d09f8f71cb668cad45" +
			"02")),
		NoPremineProof: testNoPremineProof(),
		FounderKeys:    founderKeys(),
		PoW:            PoW{K: 32, N: 26},
		Difficulty: Difficulty{
			Initial:     mustHex("01"),
			EpochLength: 16,
			LastEpochs:  8,
		},
		Version2: Version2{
			ActivationHeight: 128,
			Difficulty:       mustHex("20"),
		},
		Voting: Voting{
			EpochLength:         128,
			SoftForkEpochs:      8,
			ActivationEpochs:    8,
			InitialBlockVersion: 3,
		},
		Monetary: monetary(),
		Reemission: Reemission{
			ActivationHeight: 777_217,
			StartHeight:      2_080_800,
		},
		SnapshotInterval: 52_224,
		P2PAddress:       "0.0.0.0:9021",
		APIAddress:       "0.0.0.0:9052",
	}
}

// monetary is the emission schedule shared by every network.
func monetary() Monetary {
	return Monetary{
		FixedRatePeriod:   525_600,
		FixedRate:         75_000_000_000,
		FoundersReward:    7_500_000_000,
		EpochLength:       64_800,
		OneEpochReduction: 3_000_000_000,
		MinerRewardDelay:  720,
	}
}

func founderKeys() [][33]byte {
	return [][33]byte{
		[33]byte(mustHex("039bb5fe52359a64c99a60fd944fc5e388cbdc4d37ff091cc841c3ee79060b86" +
			"47")),
		[33]byte(mustHex("031fb52cf6e805f80d97cde289f4f757d49accf0c83fb864b27d2cf982c37f9a" +
			"8b")),
		[33]byte(mustHex("0352ac2a471339b0d23b3d2c5ce0db0e81c969f77891b9edf0bda7fd39a78184" +
			"e7")),
	}
}

func testNoPremineProof() []string {
	return []string{
		"'Chaos reigns': what the papers say about the no-deal Brexit vote",
		"习近平的两会时间|这里有份习近平两会日历，请查收！", //nolint:gosmopolitan // consensus text
		"ТАСС сообщил об обнаружении нескольких майнинговых ферм на столичных рынках",
		"000000000000000000139a3e61bd5721827b51a5309a8bfeca0b8c4b5c060931",
		"0xef1d584d77e74e3c509de625dc17893b22b73d040b5d5302bbf832065f928d03",
	}
}

func mustID(s string) *ID {
	id := ID(mustHex(s))
	return &id
}

// mustHex decodes a constant from this file.
func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic("params: invalid hex constant: " + err.Error())
	}
	return b
}
