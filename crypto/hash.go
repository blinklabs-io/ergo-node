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
	"crypto/sha256"

	"golang.org/x/crypto/blake2b"
)

// DigestSize is the length of every hash used in consensus.
const DigestSize = 32

// Digest is a 256-bit hash.
type Digest [DigestSize]byte

// Blake2b256 hashes the concatenation of data. It is the hash behind block,
// transaction and box identifiers.
func Blake2b256(data ...[]byte) Digest {
	h, err := blake2b.New256(nil)
	if err != nil {
		panic(err) // only a key can be refused, and there is none
	}
	for _, d := range data {
		h.Write(d)
	}
	var out Digest
	h.Sum(out[:0])
	return out
}

// SHA256 hashes data with SHA-256, which scripts can call.
func SHA256(data []byte) Digest { return sha256.Sum256(data) }
