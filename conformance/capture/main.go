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

// Command capture adds blocks to the corpus. It downloads each block that is in
// the index but has no checksum from a node's REST API, has the oracle check and
// encode it, and records the checksum. It needs Docker and runs from the
// repository root.
//
// Nodes discard old AD proofs, so a block may need a node that still has them.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/conformance/internal/oracle"
)

const (
	corpusDir = "conformance/corpus"
	// parentCount is how many headers scripts can see.
	parentCount = 10
)

var votingLength = map[string]uint32{"mainnet": 1024, "testnet": 128}

func main() {
	nodes := map[string]*string{
		"mainnet": flag.String("mainnet", "", "REST API `URL` of a mainnet node"),
		"testnet": flag.String("testnet", "", "REST API `URL` of a testnet node"),
	}
	flag.Parse()
	if err := run(context.Background(), nodes); err != nil {
		fmt.Fprintln(os.Stderr, "capture:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, nodes map[string]*string) error {
	index := filepath.Join(corpusDir, "index.json")
	data, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	var entries []conformance.CorpusEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("%s: %w", index, err)
	}
	reference, err := oracle.Build(ctx)
	if err != nil {
		return err
	}
	for i := range entries {
		e := &entries[i]
		if e.SHA256 != "" {
			continue
		}
		url := nodes[e.Network]
		if url == nil {
			return fmt.Errorf("%s: unknown network", e.Name())
		}
		if *url == "" {
			fmt.Printf("%s: skipped without a %s node\n", e.Name(), e.Network)
			continue
		}
		if err := capture(ctx, reference, node{*url}, e); err != nil {
			return fmt.Errorf("%s: %w", e.Name(), err)
		}
		fmt.Printf("%s: captured\n", e.Name())
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(entries); err != nil {
			return err
		}
		if err := oracle.WriteFile(index, out.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

type header struct {
	ParentID string `json:"parentId"`
}

type fullBlock struct {
	Header    header          `json:"header"`
	Extension json.RawMessage `json:"extension"`
}

type request struct {
	Name           string            `json:"name"`
	Op             string            `json:"op"`
	Network        string            `json:"network"`
	Block          json.RawMessage   `json:"block"`
	Parents        []json.RawMessage `json:"parents"`
	EpochExtension json.RawMessage   `json:"epochExtension"`
}

func capture(ctx context.Context, reference oracle.Oracle, n node, e *conformance.CorpusEntry) error {
	q := request{Name: e.Name(), Op: "sections", Network: e.Network, Parents: []json.RawMessage{}}
	if err := n.get(ctx, "/blocks/"+e.HeaderID, &q.Block); err != nil {
		return err
	}
	var top fullBlock
	if err := json.Unmarshal(q.Block, &top); err != nil {
		return err
	}
	for parent := top.Header.ParentID; len(q.Parents) < min(parentCount, int(e.Height)-1); {
		var data json.RawMessage
		if err := n.get(ctx, "/blocks/"+parent+"/header", &data); err != nil {
			return err
		}
		q.Parents = append(q.Parents, data)
		var h header
		if err := json.Unmarshal(data, &h); err != nil {
			return err
		}
		parent = h.ParentID
	}
	start := e.Height - e.Height%votingLength[e.Network]
	switch {
	case start == e.Height:
		q.EpochExtension = top.Extension
	case start > 0:
		// The heights below a block of the best chain are its own chain.
		best, err := n.bestAt(ctx, e.Height)
		if err != nil {
			return err
		}
		if best != e.HeaderID {
			return fmt.Errorf("the node's best chain has block %s at this height", best)
		}
		first, err := n.bestAt(ctx, start)
		if err != nil {
			return err
		}
		var b fullBlock
		if err := n.get(ctx, "/blocks/"+first, &b); err != nil {
			return err
		}
		q.EpochExtension = b.Extension
	}

	line, err := json.Marshal(q)
	if err != nil {
		return err
	}
	answer, err := reference.Ask(ctx, line)
	if err != nil {
		return err
	}
	var block conformance.CorpusBlock
	if err := json.Unmarshal(answer, &block); err != nil {
		return err
	}
	if block.ID != e.HeaderID || block.Height != e.Height {
		return fmt.Errorf("the node returned block %s at height %d", block.ID, block.Height)
	}
	data, err := json.Marshal(block)
	if err != nil {
		return err
	}
	var packed bytes.Buffer
	z, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := z.Write(data); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := oracle.WriteFile(filepath.Join(corpusDir, e.Name()+".json.gz"), packed.Bytes()); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	e.SHA256 = hex.EncodeToString(sum[:])
	return nil
}

type node struct{ url string }

// bestAt returns the block of the best chain at a height, which nodes list first.
func (n node) bestAt(ctx context.Context, height uint32) (string, error) {
	var ids []string
	if err := n.get(ctx, fmt.Sprintf("/blocks/at/%d", height), &ids); err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("no block at height %d", height)
	}
	return ids[0], nil
}

// get reads a JSON response, trying again when the node is busy.
func (n node) get(ctx context.Context, path string, out any) error {
	var errs []error
	for range 3 {
		err := n.getOnce(ctx, path, out)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (n node) getOnce(ctx context.Context, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.url+path, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
