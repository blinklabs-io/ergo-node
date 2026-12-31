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
	"testing"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rewrite reads an object of the type that a request names, writes it again and
// returns its identifier.
func rewrite(kind string, r *codec.Reader, w *codec.Writer) (crypto.Digest, error) {
	switch kind {
	case "header":
		h, err := ReadHeader(r)
		if err != nil {
			return crypto.Digest{}, err
		}
		return h.ID, WriteHeader(w, h)
	case "extension":
		e, err := ReadExtension(r)
		if err != nil {
			return crypto.Digest{}, err
		}
		return SectionID(TypeExtension, e.HeaderID, e.Tree().Root()), e.Write(w)
	case "adProofs":
		p, err := ReadADProofs(r)
		if err != nil {
			return crypto.Digest{}, err
		}
		return SectionID(TypeADProofs, p.HeaderID, p.Root()), p.Write(w)
	case "blockTransactions":
		b, err := ReadBlockTransactions(r)
		if err != nil {
			return crypto.Digest{}, err
		}
		return SectionID(TypeBlockTransactions, b.HeaderID, b.Tree().Root()), b.Write(w)
	default:
		panic("unknown type " + kind)
	}
}

func TestReferenceSections(t *testing.T) {
	t.Parallel()
	type request struct {
		Name  string `json:"name"`
		Type  string `json:"type"`
		Bytes string `json:"bytes"`
	}
	type response struct {
		Error     *string `json:"error"`
		ID        string  `json:"id"`
		Bytes     string  `json:"bytes"`
		Remaining int     `json:"remaining"`
	}
	ran := map[string]int{}
	for _, suite := range []string{"sections", "parse"} {
		requests, err := conformance.Requests[request](suite)
		require.NoError(t, err)
		responses, err := conformance.Responses[response](suite)
		require.NoError(t, err)
		require.Len(t, responses, len(requests))
		for i, req := range requests {
			switch req.Type {
			case "header", "extension", "adProofs", "blockTransactions":
			default:
				continue
			}
			ran[req.Type]++
			want := responses[i]
			t.Run(suite+"/"+req.Name, func(t *testing.T) {
				t.Parallel()
				data, err := hex.DecodeString(req.Bytes)
				require.NoError(t, err)
				r, w := codec.NewReader(data), new(codec.Writer)
				id, err := rewrite(req.Type, r, w)
				if want.Error != nil {
					require.Error(t, err, "the reference node: %s", *want.Error)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, want.ID, hex.EncodeToString(id[:]))
				assert.Equal(t, want.Bytes, hex.EncodeToString(w.Result()))
				assert.Equal(t, want.Remaining, r.Remaining())
			})
		}
	}
	assert.Len(t, ran, 4)
}

// The capture tool checked that each section matches its header, so its commitment
// must be the one in the header.
func TestCorpusSections(t *testing.T) {
	t.Parallel()
	blocks, err := conformance.Corpus()
	require.NoError(t, err)
	for _, block := range blocks {
		t.Run(block.Entry.Name(), func(t *testing.T) {
			t.Parallel()
			header, err := hex.DecodeString(block.Header)
			require.NoError(t, err)
			h, err := ReadHeader(codec.NewReader(header))
			require.NoError(t, err)
			require.NotNil(t, h)
			assert.Equal(t, block.ID, hex.EncodeToString(h.ID[:]))
			assert.Equal(t, block.TransactionsRoot, hex.EncodeToString(h.TransactionsRoot[:]))
			for _, section := range []struct {
				kind, bytes string
				objectType  ObjectType
				root        crypto.Digest
			}{
				{"extension", block.Extension, TypeExtension, h.ExtensionRoot},
				{"adProofs", block.ADProofs, TypeADProofs, h.ADProofsRoot},
				{"blockTransactions", block.BlockTransactions, TypeBlockTransactions, h.TransactionsRoot},
			} {
				data, err := hex.DecodeString(section.bytes)
				require.NoError(t, err)
				w := new(codec.Writer)
				id, err := rewrite(section.kind, codec.NewReader(data), w)
				require.NoError(t, err, section.kind)
				assert.Equal(t, section.bytes, hex.EncodeToString(w.Result()), section.kind)
				assert.Equal(t, SectionID(section.objectType, h.ID, section.root), id, section.kind)
			}
			headers := append([]string{block.Header}, block.Parents...)
			for _, encoded := range headers {
				data, err := hex.DecodeString(encoded)
				require.NoError(t, err)
				w := new(codec.Writer)
				id, err := rewrite("header", codec.NewReader(data), w)
				require.NoError(t, err)
				assert.Equal(t, crypto.Blake2b256(data), id)
				assert.Equal(t, encoded, hex.EncodeToString(w.Result()))
			}
		})
	}
}

func FuzzReadSections(f *testing.F) {
	kinds := []string{"header", "extension", "adProofs"}
	blocks, err := conformance.Corpus()
	require.NoError(f, err)
	for i, encoded := range []string{blocks[0].Header, blocks[0].Extension, blocks[0].ADProofs} {
		data, err := hex.DecodeString(encoded)
		require.NoError(f, err)
		f.Add(byte(i), data)
	}
	f.Fuzz(func(t *testing.T, kind byte, data []byte) {
		name := kinds[int(kind)%len(kinds)]
		w := new(codec.Writer)
		id, err := rewrite(name, codec.NewReader(data), w)
		if err != nil {
			return
		}
		again := new(codec.Writer)
		sameID, err := rewrite(name, codec.NewReader(w.Result()), again)
		require.NoError(t, err)
		assert.Equal(t, w.Result(), again.Result())
		assert.Equal(t, id, sameID)
	})
}
