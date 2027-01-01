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

package ledger

import (
	"encoding/hex"
	"fmt"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// The contracts of the genesis boxes, which are the same on every network. Their
// constants come from the emission schedule.
const (
	// emissionContract releases the rewards of miners.
	emissionContract = "101004020e36100204a00b08cd0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f8" +
		"1798ea02d192a39a8cc7a7017300730110010204020404040004c0fd4f05808c82f5f6030580b8c9e5ae0405" +
		"80f882ad16040204c0944004c0f407040004000580f882ad16d19683030191a38cc7a7019683020193c2b2a5" +
		"7300007473017302830108cdeeac93a38cc7b2a573030001978302019683040193b1a5730493c2a7c2b2a573" +
		"050093958fa3730673079973089c73097e9a730a9d99a3730b730c0599c1a7c1b2a5730d00938cc7b2a5730e" +
		"0001a390c1a7730f"
	// foundationContract releases the rewards of the foundation.
	foundationContract = "100e040004c094400580809cde91e7b0010580acc7f03704be944004808948058080c7b7e4992c0580b4c4c3" +
		"2104fe884804c0fd4f0580bcc1960b04befd4f05000400ea03d192c1b2a5730000958fa373019a73029c7303" +
		"7e997304a305958fa373059a73069c73077e997308a305958fa373099c730a7e99730ba305730cd193c2a7c2" +
		"b2a5730d00d5040800"
	// falseContract can never be spent.
	falseContract = "10010100d17300"
)

// GenesisBoxes returns the boxes that exist before the first block: the one with the
// rewards of miners, the one that proves that nothing was mined before, and the one with
// the rewards of the foundation.
func GenesisBoxes(n *params.Network) ([]*sigma.Box, error) {
	miners, foundation := n.Monetary.Supply()

	proofs := &codec.Writer{}
	for _, text := range n.NoPremineProof {
		writeBytes(proofs, []byte(text))
	}

	// The foundation's contract takes the script for its keys from a register: two of
	// them have to sign.
	keys := &codec.Writer{}
	keys.Bytes([]byte{byte(sigma.AtLeast), typeInt, 2 << 1, byte(sigma.ConcreteCollection)})
	keys.Uint64(uint64(len(n.FounderKeys)))
	keys.Byte(typeSigmaProp)
	for _, key := range n.FounderKeys {
		keys.Bytes([]byte{typeSigmaProp, byte(sigma.CreateProveDlog)})
		keys.Bytes(key[:])
	}
	script := &codec.Writer{}
	writeBytes(script, keys.Result())

	boxes := make([]*sigma.Box, 0, 3)
	for _, b := range []struct {
		value     uint64
		contract  string
		registers int
		values    []byte
	}{
		{miners, emissionContract, 0, nil},
		{params.NanoErg, falseContract, len(n.NoPremineProof), proofs.Result()},
		{foundation - params.NanoErg, foundationContract, 1, script.Result()},
	} {
		tree, err := hex.DecodeString(b.contract)
		if err != nil {
			return nil, err
		}
		w := &codec.Writer{}
		w.Uint64(b.value)
		w.Bytes(tree)
		w.Bytes([]byte{0, 0, byte(b.registers)}) //nolint:gosec // at most six; no height or tokens
		w.Bytes(b.values)
		w.Bytes(make([]byte, crypto.DigestSize+1)) // no transaction, and output 0
		box, err := sigma.NewReader(w.Result(), defaultVersion).Box()
		if err != nil {
			return nil, fmt.Errorf("genesis box: %w", err)
		}
		boxes = append(boxes, box)
	}
	return boxes, nil
}

// The codes of the types of values in genesis boxes.
const (
	typeInt       = 4
	typeSigmaProp = 8
	typeByteColl  = 14
)

// writeBytes writes a constant that is a collection of bytes.
func writeBytes(w *codec.Writer, b []byte) {
	w.Byte(typeByteColl)
	w.Uint64(uint64(len(b)))
	w.Bytes(b)
}
