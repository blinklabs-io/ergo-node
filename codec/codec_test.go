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

package codec

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/blinklabs-io/ergo-node/conformance"
)

type readRequest struct {
	Name  string   `json:"name"`
	Bytes string   `json:"bytes"`
	As    []string `json:"as"`
	Limit *int     `json:"limit"`
}

type readResponse struct {
	Name      string          `json:"name"`
	Values    json.RawMessage `json:"values"`
	Written   string          `json:"written"`
	Remaining int             `json:"remaining"`
	Error     string          `json:"error"`
}

// readOne reads one primitive, named as in the oracle's requests, and writes it
// again.
func readOne(r *Reader, w *Writer, kind string) (any, error) {
	kind, arg, _ := strings.Cut(kind, ":")
	n, err := strconv.Atoi(arg)
	if arg != "" && err != nil {
		return nil, err
	}
	switch kind {
	case "byte":
		v, err := r.Byte()
		return v, then(err, func() { w.Byte(v) })
	case "peek":
		return r.Peek()
	case "int16":
		v, err := r.Int16()
		return v, then(err, func() { w.Int16(v) })
	case "uint16":
		v, err := r.Uint16()
		return v, then(err, func() { w.Uint16(v) })
	case "int32":
		v, err := r.Int32()
		return v, then(err, func() { w.Int32(v) })
	case "uint32":
		v, err := r.Uint32()
		return v, then(err, func() { w.Uint32(v) })
	case "uint31":
		v, err := r.Uint31()
		return v, then(err, func() { w.Uint32(uint32(v)) }) //nolint:gosec // never negative
	case "int64":
		v, err := r.Int64()
		return v, then(err, func() { w.Int64(v) })
	case "uint64":
		v, err := r.Uint64()
		return v, then(err, func() { w.Uint64(v) })
	case "option":
		v, err := r.Option()
		return v, then(err, func() { w.Option(v) })
	case "bytes":
		v, err := r.Bytes(n)
		return hex.EncodeToString(v), then(err, func() { w.Bytes(v) })
	case "bytesUpTo":
		v, err := r.BytesUpTo(n)
		return hex.EncodeToString(v), then(err, func() { w.Bytes(v) })
	case "bits":
		v, err := r.Bits(n)
		return v, then(err, func() { w.Bits(v) })
	default:
		return nil, fmt.Errorf("unknown primitive %q", kind)
	}
}

func then(err error, write func()) error {
	if err == nil {
		write()
	}
	return err
}

func TestReferenceValues(t *testing.T) {
	t.Parallel()
	requests, err := conformance.Requests[readRequest]("read")
	require.NoError(t, err)
	responses, err := conformance.Responses[readResponse]("read")
	require.NoError(t, err)
	require.Len(t, responses, len(requests))
	require.NotEmpty(t, requests)

	for i, req := range requests {
		want := responses[i]
		t.Run(req.Name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, req.Name, want.Name)
			data, err := hex.DecodeString(req.Bytes)
			require.NoError(t, err)
			r, w := NewReader(data), &Writer{}
			if req.Limit != nil {
				r.SetLimit(*req.Limit)
			}
			values := []any{}
			var readErr error
			for _, kind := range req.As {
				var v any
				if v, readErr = readOne(r, w, kind); readErr != nil {
					break
				}
				values = append(values, v)
			}
			got, err := json.Marshal(values)
			require.NoError(t, err)
			assert.Equal(t, string(want.Values), string(got))
			assert.Equal(t, want.Written, hex.EncodeToString(w.Result()))
			if want.Error == "" {
				require.NoError(t, readErr)
				assert.Equal(t, want.Remaining, r.Remaining())
				return
			}
			require.Error(t, readErr)
			// The reference node keeps an ErgoTree that breaks a validation rule,
			// so callers must be able to tell this error from the others.
			assert.Equal(t,
				strings.Contains(want.Error, "ValidationRule(1014"),
				errors.Is(readErr, ErrLimit), "%v", readErr)
		})
	}
}

func TestBytesDoNotOverwriteInput(t *testing.T) {
	t.Parallel()
	data := []byte{1, 2, 3}
	v, err := NewReader(data).Bytes(1)
	require.NoError(t, err)
	_ = append(v, 9)
	assert.Equal(t, []byte{1, 2, 3}, data)
}

func TestSeek(t *testing.T) {
	t.Parallel()
	r := NewReader([]byte{1, 2, 3})
	_, err := r.Bytes(2)
	require.NoError(t, err)
	require.Equal(t, 2, r.Position())
	require.NoError(t, r.Seek(0))
	require.Equal(t, 3, r.Remaining())
	require.NoError(t, r.Seek(3))
	require.Zero(t, r.Remaining())
	for _, p := range []int{-1, 4, math.MaxInt} {
		require.Error(t, r.Seek(p))
		require.Equal(t, 3, r.Position())
	}
}

func FuzzReader(f *testing.F) {
	kinds := []string{
		"byte", "peek", "int16", "uint16", "int32", "uint32", "uint31", "int64",
		"uint64", "option", "bytes:", "bytesUpTo:", "bits:",
	}
	f.Add([]byte{0, 1, 2, 3}, []byte{0xff, 0x80, 1}, 3, 5)
	f.Fuzz(func(t *testing.T, ops, data []byte, limit, size int) {
		input := bytes.Clone(data)
		r := NewReader(data)
		r.SetLimit(limit)
		for _, op := range ops {
			kind := kinds[int(op)%len(kinds)]
			if strings.HasSuffix(kind, ":") {
				kind += strconv.Itoa(size)
			}
			var w Writer
			before := r.Position()
			v, err := readOne(r, &w, kind)
			if r.Position() < before || r.Position() > len(data) {
				t.Fatalf("%s moved from %d to %d of %d", kind, before, r.Position(), len(data))
			}
			if err != nil {
				return
			}
			if kind == "peek" {
				continue
			}
			again, err := readOne(NewReader(w.Result()), &Writer{}, kind)
			if strings.HasPrefix(kind, "bytesUpTo") && size > len(data) {
				continue
			}
			require.NoError(t, err)
			require.Equal(t, v, again, "%s after writing it again", kind)
		}
		require.Equal(t, input, data)
	})
}
