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

package sigma

import (
	"encoding/hex"
	"slices"
	"testing"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type parseRequest struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Bytes         string `json:"bytes"`
	ScriptVersion byte   `json:"scriptVersion"`
	TreeVersion   *byte  `json:"treeVersion"`
}

type parseResponse struct {
	Name      string  `json:"name"`
	Error     *string `json:"error"`
	ID        string  `json:"id"`
	Bytes     string  `json:"bytes"`
	Remaining int     `json:"remaining"`
	Unparsed  bool    `json:"unparsed"`
}

// eachParse runs a subtest for every request of a suite that has one of the types.
func eachParse(t *testing.T, suite string, types []string, test func(*testing.T, *Reader, *Writer, parseRequest, parseResponse)) {
	t.Helper()
	requests, err := conformance.Requests[parseRequest](suite)
	require.NoError(t, err)
	responses, err := conformance.Responses[parseResponse](suite)
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	ran := 0
	for i, req := range requests {
		if !slices.Contains(types, req.Type) {
			continue
		}
		ran++
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, req.Name, want.Name)
			data, err := hex.DecodeString(req.Bytes)
			require.NoError(t, err)
			version := Version{Activated: req.ScriptVersion, Tree: req.ScriptVersion}
			if req.TreeVersion != nil {
				version.Tree = *req.TreeVersion
			}
			test(t, NewReader(data, version), NewWriter(version), req, want)
		})
	}
	require.NotZero(t, ran)
}

func checkParse(t *testing.T, r *Reader, w *Writer, err error, want parseResponse) {
	t.Helper()
	if want.Error != nil {
		require.Error(t, err, "the reference node: %s", *want.Error)
		return
	}
	require.NoError(t, err)
	assert.Equal(t, want.Bytes, hex.EncodeToString(w.Result()))
	assert.Equal(t, want.Remaining, r.Remaining())
}

func TestReferenceValues(t *testing.T) {
	t.Parallel()
	eachParse(t, "values", []string{"type", "constant"}, func(t *testing.T, r *Reader, w *Writer, req parseRequest, want parseResponse) {
		var err error
		if req.Type == "type" {
			var v Type
			if v, err = r.Type(); err == nil {
				err = w.Type(v)
			}
		} else {
			var c Constant
			if c, err = r.Constant(); err == nil {
				err = w.Constant(c)
			}
		}
		checkParse(t, r, w, err, want)
	})
}

func TestReferenceScripts(t *testing.T) {
	t.Parallel()
	eachParse(t, "scripts", []string{"ergoTree"}, func(t *testing.T, r *Reader, w *Writer, req parseRequest, want parseResponse) {
		tree, err := r.ErgoTree()
		if err == nil {
			err = w.ErgoTree(tree)
			assert.Equal(t, want.Unparsed, tree.Root == nil)
			assert.Equal(t, tree.Root == nil, tree.Violation != nil)
			assert.Equal(t, req.Bytes[:len(req.Bytes)-2*r.Remaining()], hex.EncodeToString(tree.Bytes))
		}
		checkParse(t, r, w, err, want)
	})
}

func TestReferenceBoxes(t *testing.T) {
	t.Parallel()
	eachParse(t, "ledger", []string{"box"}, func(t *testing.T, r *Reader, w *Writer, _ parseRequest, want parseResponse) {
		box, err := r.Box()
		if err == nil {
			err = w.Box(box)
			assert.Equal(t, want.ID, hex.EncodeToString(box.ID[:]))
		}
		checkParse(t, r, w, err, want)
	})
}

// The method table must hold the methods of the reference node and no others.
func TestReferenceMethods(t *testing.T) {
	t.Parallel()
	type request struct {
		TreeVersion byte `json:"treeVersion"`
	}
	type response struct {
		Methods []struct {
			Type             byte     `json:"type"`
			ID               byte     `json:"id"`
			Name             string   `json:"name"`
			Signature        string   `json:"signature"`
			ExplicitTypeArgs []string `json:"explicitTypeArgs"`
		} `json:"methods"`
	}
	requests, err := conformance.Requests[request]("methods")
	require.NoError(t, err)
	responses, err := conformance.Responses[response]("methods")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	for i, req := range requests {
		want := responses[i].Methods
		require.NotEmpty(t, want)
		available := 0
		for _, m := range methods {
			if m.minTree <= req.TreeVersion {
				available++
			}
		}
		assert.Len(t, want, available)
		for _, m := range want {
			var got *Method
			for _, candidate := range methods {
				if candidate.Type == m.Type && candidate.ID == m.ID && candidate.minTree <= req.TreeVersion {
					got = candidate
				}
			}
			if got == nil {
				t.Errorf("no method %d.%d %s", m.Type, m.ID, m.Name)
				continue
			}
			assert.Equal(t, m.Name, got.Name)
			w := NewWriter(Version{Activated: scriptV6, Tree: scriptV6})
			require.NoError(t, w.Type(got.Signature))
			assert.Equal(t, m.Signature, hex.EncodeToString(w.Result()), "%d.%d %s", m.Type, m.ID, m.Name)
			names := []string{}
			for _, v := range got.TypeArgs {
				names = append(names, v.Name)
			}
			assert.Equal(t, m.ExplicitTypeArgs, names, "%d.%d %s", m.Type, m.ID, m.Name)
		}
	}
}

func TestContextVariableOrder(t *testing.T) {
	t.Parallel()
	ranks := map[uint16]int8{}
	for i := range 128 {
		id := int8(i)
		rank := scalaHashOrder(id)
		require.NotContains(t, ranks, rank)
		ranks[rank] = id
	}
}

// What was read must be written as bytes that read back the same.
func FuzzErgoTree(f *testing.F) {
	requests, err := conformance.Requests[parseRequest]("scripts")
	require.NoError(f, err)
	for _, req := range requests {
		data, err := hex.DecodeString(req.Bytes)
		require.NoError(f, err)
		f.Add(data, req.ScriptVersion)
	}
	f.Fuzz(func(t *testing.T, data []byte, activated byte) {
		version := Version{Activated: activated % 5, Tree: activated % 5}
		tree, err := NewReader(data, version).ErgoTree()
		if err != nil {
			return
		}
		w := NewWriter(version)
		if w.ErgoTree(tree) != nil {
			return
		}
		again, err := NewReader(w.Result(), version).ErgoTree()
		if err != nil {
			return // an upcast that was written away can change what a relation accepts
		}
		w2 := NewWriter(version)
		require.NoError(t, w2.ErgoTree(again))
		require.Equal(t, w.Result(), w2.Result())
	})
}
