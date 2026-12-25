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

package conformance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rerun = "run make fixtures"

func readManifest(t *testing.T) Manifest {
	t.Helper()
	data, err := testdata.ReadFile("testdata/manifest.json")
	require.NoError(t, err)
	var m Manifest
	require.NoError(t, json.Unmarshal(data, &m))
	return m
}

func checksum(t *testing.T, name string) string {
	t.Helper()
	data, err := testdata.ReadFile("testdata/" + name)
	require.NoError(t, err)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestFilesMatchManifest(t *testing.T) {
	t.Parallel()
	listed := map[string]bool{"manifest.json": true}
	for _, f := range readManifest(t).Files {
		requests := strings.TrimSuffix(f.Name, ".responses.jsonl") + ".requests.jsonl"
		listed[f.Name], listed[requests] = true, true
		assert.Equal(t, f.SHA256, checksum(t, f.Name), "%s changed: %s", f.Name, rerun)
		assert.Equal(t, f.RequestsSHA256, checksum(t, requests), "%s changed: %s", requests, rerun)
	}
	entries, err := testdata.ReadDir("testdata")
	require.NoError(t, err)
	for _, e := range entries {
		assert.True(t, listed[e.Name()], "%s is not in the manifest: %s", e.Name(), rerun)
	}
}

func TestManifestMatchesPinnedReference(t *testing.T) {
	t.Parallel()
	dockerfile, err := os.ReadFile("oracle/Dockerfile")
	require.NoError(t, err)
	m := readManifest(t)
	assert.Contains(t, string(dockerfile), "FROM "+m.Image+" AS reference\n", rerun)
}

func TestEveryRequestHasAResponse(t *testing.T) {
	t.Parallel()
	type record struct{ Name string }
	for _, f := range readManifest(t).Files {
		suite := strings.TrimSuffix(path.Base(f.Name), ".responses.jsonl")
		requests, err := Requests[record](suite)
		require.NoError(t, err)
		responses, err := Responses[record](suite)
		require.NoError(t, err)
		require.NotEmpty(t, requests)
		assert.Equal(t, requests, responses, suite)
	}
}

// Mainnet accepted these blocks, so an oracle that rejects one or computes
// another state is set up wrongly.
func TestOracleAgreesWithMainnetBlocks(t *testing.T) {
	t.Parallel()
	type request struct {
		Name   string
		Blocks []struct {
			Header struct{ ID, StateRoot string }
		}
	}
	type response struct {
		Blocks []struct{ ID, StateDigest, Error string }
	}
	requests, err := Requests[request]("blocks")
	require.NoError(t, err)
	responses, err := Responses[response]("blocks")
	require.NoError(t, err)
	require.Equal(t, "mainnet-1-10", requests[0].Name)
	require.Len(t, responses[0].Blocks, len(requests[0].Blocks))
	for i, want := range requests[0].Blocks {
		got := responses[0].Blocks[i]
		assert.Empty(t, got.Error)
		assert.Equal(t, want.Header.ID, got.ID)
		assert.Equal(t, want.Header.StateRoot, got.StateDigest)
	}
}
