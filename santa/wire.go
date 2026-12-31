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
	"fmt"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/sigma"
)

const (
	wireSchema = "santa-wire/v1"

	outcomeErrored = "errored"
)

// wireEntry holds the fields of an entry that the runner may see. The expected
// answer is not one of them.
type wireEntry struct {
	Kind    string `json:"kind"`
	Bytes   string `json:"bytes_hex"`
	Version struct {
		Activated byte `json:"activated"`
		Tree      byte `json:"ergoTree"`
	} `json:"version"`
}

// answerWire reads the bytes of an entry and writes the object again.
func answerWire(raw json.RawMessage) (answer map[string]any) {
	defer func() {
		if p := recover(); p != nil {
			answer = map[string]any{"bytes_hex": nil, "error": outcomePanicked, "note": fmt.Sprint(p)}
		}
	}()
	var e wireEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return errored(err)
	}
	data, err := hex.DecodeString(e.Bytes)
	if err != nil {
		return errored(err)
	}
	roundTrip, ok := wireKinds[e.Kind]
	if !ok {
		return map[string]any{"bytes_hex": nil, "error": outcomeNotImplemented}
	}
	written, err := roundTrip(data, sigma.Version{Activated: e.Version.Activated, Tree: e.Version.Tree})
	if err != nil {
		return errored(err)
	}
	return map[string]any{"bytes_hex": hex.EncodeToString(written), "error": nil}
}

func errored(err error) map[string]any {
	return map[string]any{"bytes_hex": nil, "error": outcomeErrored, "reason": err.Error()}
}

var wireKinds = map[string]func([]byte, sigma.Version) ([]byte, error){
	"Constant":     roundTrip((*sigma.Reader).Constant, (*sigma.Writer).Constant),
	"SigmaBoolean": roundTrip((*sigma.Reader).Proposition, (*sigma.Writer).Proposition),
	"ErgoTree":     roundTrip((*sigma.Reader).ErgoTreeOfAnyType, (*sigma.Writer).ErgoTree),
	"Box":          roundTrip((*sigma.Reader).Box, (*sigma.Writer).Box),
	"Transaction": roundTrip(ledger.ReadTransaction, func(w *sigma.Writer, t *ledger.Transaction) error {
		return t.Write(w)
	}),
	// The section names its own version.
	"BlockTransactions": func(data []byte, _ sigma.Version) ([]byte, error) {
		b, err := ledger.ReadBlockTransactions(codec.NewReader(data))
		if err != nil {
			return nil, err
		}
		w := new(codec.Writer)
		err = b.Write(w)
		return w.Result(), err
	},
}

func roundTrip[T any](
	read func(*sigma.Reader) (T, error), write func(*sigma.Writer, T) error,
) func([]byte, sigma.Version) ([]byte, error) {
	return func(data []byte, version sigma.Version) ([]byte, error) {
		v, err := read(sigma.NewReader(data, version))
		if err != nil {
			return nil, err
		}
		w := sigma.NewWriter(version)
		err = write(w, v)
		return w.Result(), err
	}
}
