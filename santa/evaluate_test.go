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

package main

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// evaluateRequest is a random script and the box and variables that it can read.
type evaluateRequest struct {
	Name      string            `json:"name"`
	Tree      string            `json:"tree"`
	Version   byte              `json:"scriptVersion"`
	Extension map[string]string `json:"extension"`
	Registers []string          `json:"registers"`
	CostLimit *int64            `json:"costLimit"`
}

func (q *evaluateRequest) run() (any, int64, error) {
	e := evalEntry{Extension: bindings{}, SelfRegisters: bindings{}}
	e.Version.Activated = q.Version
	binding := func(encoded string) json.RawMessage {
		return json.RawMessage(`{"kind":"Value","bytes_hex":"` + encoded + `"}`)
	}
	for id, encoded := range q.Extension {
		e.Extension[id] = binding(encoded)
	}
	for i, encoded := range q.Registers {
		e.SelfRegisters[strconv.Itoa(4+i)] = binding(encoded)
	}
	data, err := hex.DecodeString(q.Tree)
	if err != nil {
		return nil, 0, err
	}
	tree, err := newReader(data, unversioned).ErgoTreeOfAnyType()
	if err != nil {
		return nil, 0, err
	}
	c, err := e.dummyContext(data, tree)
	if err != nil {
		return nil, 0, err
	}
	limit := int64(evalCostLimit)
	if q.CostLimit != nil {
		limit = *q.CostLimit
	}
	value, cost, err := tree.Evaluate(c, q.Version, limit)
	if err != nil {
		return nil, 0, err
	}
	encoded, err := encodeValue(value)
	return encoded, cost, err
}

// Most scripts combine operations at random. Some have operands of a wrong type, which
// the reference node does not always reject.
func TestReferenceEvaluations(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[evaluateRequest]("evaluate")
	require.NoError(t, err)
	responses, err := conformance.Responses[struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
		Cost  int64           `json:"cost"`
		Error *string         `json:"error"`
	}]("evaluate")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	accepted := 0
	for i, q := range requests {
		want := responses[i]
		require.Equal(t, q.Name, want.Name)
		value, cost, err := q.run()
		if want.Error != nil {
			assert.Error(t, err, "%s: %s", q.Name, *want.Error)
			continue
		}
		if !assert.NoError(t, err, q.Name) {
			continue
		}
		accepted++
		got, err := json.Marshal(value)
		require.NoError(t, err)
		assert.JSONEq(t, string(want.Value), string(got), q.Name)
		assert.Equal(t, want.Cost, cost, q.Name)
	}
	assert.NotZero(t, accepted)
}

// The suite numbers variables 0 to 255, and the reference node stores them as signed
// bytes.
func TestBindingVariableIDs(t *testing.T) {
	t.Parallel()
	value := json.RawMessage(`{"kind":"Value","bytes_hex":"1100"}`)
	for key, want := range map[string]int8{"0": 0, "127": 127, "128": -128, "200": -56, "255": -1} {
		x, err := bindings{key: value}.decode(1)
		require.NoError(t, err, key)
		require.Len(t, x, 1, key)
		assert.Equal(t, want, x[0].ID, key)
	}
	for _, key := range []string{"256", "-1", "+1", "", "a"} {
		_, err := bindings{key: value}.decode(1)
		assert.Error(t, err, "%q", key)
	}
}
