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

// Package ledger implements transactions and the sections of a block.
package ledger

import (
	"errors"
	"fmt"
	"math"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/sigma"
)

const (
	// maxTokenIDs is the longest table of token identifiers that the reference node
	// makes room for.
	maxTokenIDs = 100_000
	maxOutputs  = math.MaxInt16

	// WitnessIDSize is one byte shorter than a transaction identifier, which tells
	// the two apart in the Merkle tree of a block.
	WitnessIDSize = crypto.DigestSize - 1
)

// ErrMalformed reports bytes or values that do not form a valid object.
var ErrMalformed = errors.New("malformed")

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// Input spends a box.
type Input struct {
	BoxID     crypto.Digest
	Proof     []byte
	Extension sigma.ContextExtension
}

// Transaction spends boxes and creates new ones.
type Transaction struct {
	Inputs []Input
	// DataInputs are boxes that scripts can read and that stay unspent.
	DataInputs []crypto.Digest
	Outputs    []sigma.BoxCandidate
	// ID is the hash of the signing message.
	ID crypto.Digest
}

// ReadTransaction reads a transaction.
func ReadTransaction(r *sigma.Reader) (*Transaction, error) {
	t := new(Transaction)
	n, err := r.Uint16()
	if err != nil {
		return nil, err
	}
	for range n {
		in, err := readInput(r)
		if err != nil {
			return nil, err
		}
		t.Inputs = append(t.Inputs, in)
	}
	if n, err = r.Uint16(); err != nil {
		return nil, err
	}
	if t.DataInputs, err = readDigests(r, int(n)); err != nil {
		return nil, err
	}

	count, err := r.Uint31()
	if err != nil {
		return nil, err
	}
	if count > maxTokenIDs {
		return nil, malformed("%d token identifiers", count)
	}
	tokens, err := readDigests(r, int(count))
	if err != nil {
		return nil, err
	}
	if n, err = r.Uint16(); err != nil {
		return nil, err
	}
	for range n {
		out, err := r.BoxCandidate(tokens)
		if err != nil {
			return nil, err
		}
		t.Outputs = append(t.Outputs, *out)
	}
	message, err := t.SigningMessage(r.Version())
	if err != nil {
		return nil, err
	}
	t.ID = crypto.Blake2b256(message)
	return t, nil
}

func readInput(r *sigma.Reader) (Input, error) {
	var in Input
	id, err := r.Bytes(crypto.DigestSize)
	if err != nil {
		return in, err
	}
	copy(in.BoxID[:], id)
	n, err := r.Uint16()
	if err != nil {
		return in, err
	}
	if n > 0 {
		if in.Proof, err = r.Bytes(int(n)); err != nil {
			return in, err
		}
	}
	in.Extension, err = r.ContextExtension()
	return in, err
}

// readDigests never returns nil without an error.
func readDigests(r *sigma.Reader, n int) ([]crypto.Digest, error) {
	digests := make([]crypto.Digest, 0, min(n, r.Remaining()/crypto.DigestSize))
	for range n {
		b, err := r.Bytes(crypto.DigestSize)
		if err != nil {
			return nil, err
		}
		digests = append(digests, crypto.Digest(b))
	}
	return digests, nil
}

// Write writes the transaction.
func (t *Transaction) Write(w *sigma.Writer) error { return t.write(w, true) }

func (t *Transaction) write(w *sigma.Writer, proofs bool) error {
	if len(t.Inputs) > math.MaxUint16 || len(t.DataInputs) > math.MaxUint16 || len(t.Outputs) > maxOutputs {
		return malformed("transaction with %d inputs, %d data inputs and %d outputs",
			len(t.Inputs), len(t.DataInputs), len(t.Outputs))
	}
	w.Uint64(uint64(len(t.Inputs)))
	for _, in := range t.Inputs {
		w.Bytes(in.BoxID[:])
		proof := in.Proof
		if !proofs {
			proof = nil
		}
		if len(proof) > math.MaxUint16 {
			return malformed("proof of %d bytes", len(proof))
		}
		w.Uint64(uint64(len(proof)))
		w.Bytes(proof)
		if err := w.ContextExtension(in.Extension); err != nil {
			return err
		}
	}
	w.Uint64(uint64(len(t.DataInputs)))
	for _, id := range t.DataInputs {
		w.Bytes(id[:])
	}
	tokens, positions := t.tokenIDs()
	w.Uint32(uint32(len(tokens))) //nolint:gosec // at most 255 for each output
	for _, id := range tokens {
		w.Bytes(id[:])
	}
	w.Uint64(uint64(len(t.Outputs)))
	for i := range t.Outputs {
		if err := w.BoxCandidate(&t.Outputs[i], positions); err != nil {
			return err
		}
	}
	return nil
}

// tokenIDs returns the distinct tokens of the outputs in the order in which they
// first occur, and the position of each. The positions are never nil.
func (t *Transaction) tokenIDs() ([]crypto.Digest, map[crypto.Digest]int) {
	var ids []crypto.Digest
	positions := map[crypto.Digest]int{}
	for _, out := range t.Outputs {
		for _, token := range out.Tokens {
			if _, ok := positions[token.ID]; !ok {
				positions[token.ID] = len(ids)
				ids = append(ids, token.ID)
			}
		}
	}
	return ids, positions
}

// SigningMessage returns the bytes that proofs sign, which are those of the
// transaction with empty proofs. The version is the one the transaction was read
// with.
func (t *Transaction) SigningMessage(version sigma.Version) ([]byte, error) {
	w := sigma.NewWriter(version)
	err := t.write(w, false)
	return w.Result(), err
}

// WitnessID returns the identifier of the proofs.
func (t *Transaction) WitnessID() [WitnessIDSize]byte {
	var proofs []byte
	for _, in := range t.Inputs {
		proofs = append(proofs, in.Proof...)
	}
	hash := crypto.Blake2b256(proofs)
	return [WitnessIDSize]byte(hash[1:])
}

// Box returns the box that an output creates.
func (t *Transaction) Box(output uint16, version sigma.Version) (*sigma.Box, error) {
	if int(output) >= len(t.Outputs) {
		return nil, malformed("output %d of %d", output, len(t.Outputs))
	}
	b := &sigma.Box{BoxCandidate: t.Outputs[output], TransactionID: t.ID, Index: output}
	w := sigma.NewWriter(version)
	if err := w.Box(b); err != nil {
		return nil, err
	}
	b.Bytes = w.Result()
	b.ID = crypto.Blake2b256(b.Bytes)
	return b, nil
}
