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

package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/blinklabs-io/ergo-node/avltree"
)

const treeSchema = "santa-authds/v1"

// treeEntry holds the fields of an entry that the runner may see. The expected answer
// is not one of them.
type treeEntry struct {
	Kind     string `json:"kind"`
	Settings struct {
		KeyLength     int32  `json:"key_length"`
		ValueLength   *int32 `json:"value_length"`
		MaxOperations *int32 `json:"max_num_operations"`
		MaxRemovals   *int32 `json:"max_deletes"`
	} `json:"settings"`
	Payload struct {
		Operations []treeOperation `json:"operations"`
		ProveAfter []int           `json:"gen_proof_after"`
		Digest     hexBytes        `json:"starting_digest_hex"`
		Proof      hexBytes        `json:"proof_hex"`
	} `json:"payload"`
}

type treeOperation struct {
	Tag   string   `json:"tag"`
	Key   hexBytes `json:"key_hex"`
	Value hexBytes `json:"value_hex"`
	Delta int64    `json:"delta,string"`
}

// hexBytes are bytes that JSON holds as hexadecimal digits.
type hexBytes []byte

func (b *hexBytes) UnmarshalText(text []byte) error {
	decoded, err := hex.DecodeString(string(text))
	*b = decoded
	return err
}

var treeOperations = map[string]avltree.OperationKind{
	"Lookup":         avltree.Lookup,
	"Insert":         avltree.Insert,
	"Update":         avltree.Update,
	"InsertOrUpdate": avltree.InsertOrUpdate,
	"Remove":         avltree.Remove,
	"RemoveIfExists": avltree.RemoveIfExists,
	"UpdateLongBy":   avltree.Add,
}

func (o *treeOperation) operation() (avltree.Operation, error) {
	if o.Tag == "UnknownModification" {
		// The reference implementation gives it no key, so it always fails.
		return avltree.Operation{}, nil
	}
	kind, ok := treeOperations[o.Tag]
	if !ok {
		return avltree.Operation{}, fmt.Errorf("unknown operation %q", o.Tag)
	}
	return avltree.Operation{Kind: kind, Key: o.Key, Value: o.Value, Delta: o.Delta}, nil
}

// answerTree answers a question about authenticated trees.
func answerTree(raw json.RawMessage) (answer map[string]any) {
	defer func() {
		if p := recover(); p != nil {
			answer = map[string]any{"error": outcomePanicked, "note": fmt.Sprint(p)}
		}
	}()
	var e treeEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return map[string]any{"error": outcomeErrored}
	}
	respond, ok := treeKinds[e.Kind]
	if !ok {
		return map[string]any{"error": outcomeNotImplemented}
	}
	answer, err := respond(&e)
	if err != nil {
		return map[string]any{"error": outcomeErrored}
	}
	answer["error"] = nil
	return answer
}

var treeKinds = map[string]func(*treeEntry) (map[string]any, error){
	"avl_prove":  proveTree,
	"avl_verify": verifyTree,
}

func (e *treeEntry) config() avltree.Config {
	c := avltree.Config{KeyLength: e.Settings.KeyLength}
	if e.Settings.ValueLength != nil {
		c.ValueLength, c.FixedValueLength = *e.Settings.ValueLength, true
	}
	return c
}

func (e *treeEntry) operations() ([]avltree.Operation, error) {
	operations := make([]avltree.Operation, 0, len(e.Payload.Operations))
	for _, o := range e.Payload.Operations {
		op, err := o.operation()
		if err != nil {
			return nil, err
		}
		operations = append(operations, op)
	}
	return operations, nil
}

func proveTree(e *treeEntry) (map[string]any, error) {
	operations, err := e.operations()
	if err != nil {
		return nil, err
	}
	prover, err := avltree.NewProver(e.config())
	if err != nil {
		return nil, err
	}
	proofs, digests := []any{}, []any{}
	ends := e.Payload.ProveAfter
	for i, op := range operations {
		if _, _, err := prover.Perform(op); err != nil {
			return nil, err
		}
		for len(ends) > 0 && ends[0] == i {
			digest := prover.Digest()
			proofs = append(proofs, hex.EncodeToString(prover.Proof()))
			digests = append(digests, hex.EncodeToString(digest[:]))
			ends = ends[1:]
		}
	}
	if len(ends) > 0 {
		return nil, errors.New("proof after an operation that does not exist")
	}
	return map[string]any{"proofs": proofs, "digests": digests}, nil
}

func verifyTree(e *treeEntry) (map[string]any, error) {
	operations, err := e.operations()
	if err != nil {
		return nil, err
	}
	var limits *avltree.Limits
	if most := e.Settings.MaxOperations; most != nil {
		limits = &avltree.Limits{Operations: *most, Removals: *most}
		if e.Settings.MaxRemovals != nil {
			limits.Removals = *e.Settings.MaxRemovals
		}
	}
	verifier, err := avltree.NewVerifier(e.config(), e.Payload.Digest, e.Payload.Proof, limits)
	if errors.Is(err, avltree.ErrProof) {
		return map[string]any{"proof_accepted": false, "results": []any{}, "new_digest_hex": nil}, nil
	}
	if err != nil {
		return nil, err
	}
	results := []any{}
	for _, op := range operations {
		value, found, err := verifier.Perform(op)
		result := map[string]any{"ok": err == nil, "value": nil}
		if found {
			result["value"] = hex.EncodeToString(value)
		}
		results = append(results, result)
	}
	answer := map[string]any{"proof_accepted": true, "results": results, "new_digest_hex": nil}
	digest, err := verifier.Digest()
	switch {
	case err == nil:
		answer["new_digest_hex"] = hex.EncodeToString(digest[:])
	case !errors.Is(err, avltree.ErrProof):
		return nil, err
	}
	return answer, nil
}
