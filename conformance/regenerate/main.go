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

// Command regenerate asks the oracle every committed request again, rewrites the
// response files and the manifest, and reports what changed. It needs Docker and
// runs from the repository root.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/blinklabs-io/ergo-node/conformance/internal/oracle"
)

const (
	dataDir   = "conformance/testdata"
	runOracle = "docker run --rm -i " + oracle.Image
)

var referenceImage = regexp.MustCompile(`(?m)^FROM (\S+) AS reference$`)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "regenerate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	dockerfile, err := os.ReadFile(filepath.Join(oracle.Dir, "Dockerfile"))
	if err != nil {
		return err
	}
	match := referenceImage.FindSubmatch(dockerfile)
	if match == nil {
		return errors.New("no reference image in the oracle Dockerfile")
	}
	reference, err := oracle.Build(ctx)
	if err != nil {
		return err
	}

	paths, err := filepath.Glob(filepath.Join(dataDir, "*.requests.jsonl"))
	if err != nil {
		return err
	}
	manifest := conformance.Manifest{Image: string(match[1])}
	outputs := make(map[string][]byte, len(paths))
	for _, path := range paths {
		requests, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		responses, err := reference.Ask(ctx, requests)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		suite := strings.TrimSuffix(filepath.Base(path), ".requests.jsonl")
		name := suite + ".responses.jsonl"
		outputs[name] = responses
		manifest.Files = append(manifest.Files, conformance.File{
			Name:           name,
			Command:        runOracle + " < " + filepath.Base(path),
			SHA256:         checksum(responses),
			RequestsSHA256: checksum(requests),
		})
		if suite == "params" {
			var params struct {
				ReferenceVersion string `json:"referenceVersion"`
			}
			if err := json.Unmarshal(responses, &params); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			manifest.ReferenceVersion = params.ReferenceVersion
		}
	}
	var encoded bytes.Buffer
	enc := json.NewEncoder(&encoded)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(manifest); err != nil {
		return err
	}
	outputs["manifest.json"] = encoded.Bytes()

	// Nothing is written until every suite has succeeded.
	for name, data := range outputs {
		if err := replace(filepath.Join(dataDir, name), data); err != nil {
			return err
		}
	}
	return nil
}

func replace(path string, data []byte) error {
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, line := range difference(old, data) {
		fmt.Printf("%s: %s\n", path, line)
	}
	return oracle.WriteFile(path, data)
}

// difference describes how the lines of a file changed, naming the first byte
// that differs in each.
func difference(old, updated []byte) []string {
	if len(old) == 0 {
		return []string{fmt.Sprintf("created with %d bytes", len(updated))}
	}
	if bytes.Equal(old, updated) {
		return []string{"unchanged"}
	}
	a, b := bytes.Split(old, []byte("\n")), bytes.Split(updated, []byte("\n"))
	var out []string
	for i := range max(len(a), len(b)) {
		switch {
		case i >= len(a):
			out = append(out, fmt.Sprintf("line %d added", i+1))
		case i >= len(b):
			out = append(out, fmt.Sprintf("line %d removed", i+1))
		case !bytes.Equal(a[i], b[i]):
			at := 0
			for at < min(len(a[i]), len(b[i])) && a[i][at] == b[i][at] {
				at++
			}
			out = append(out, fmt.Sprintf(
				"line %d differs from byte %d (%d bytes, was %d)",
				i+1, at+1, len(b[i]), len(a[i]),
			))
		}
	}
	return out
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
