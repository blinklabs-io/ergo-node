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
	"archive/tar"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/blinklabs-io/ergo-node/conformance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//go:embed suite/suite.tar.gz
var suiteArchive []byte

//go:embed suite/eval.tar.gz
var evalArchive []byte

//go:embed divergences.json
var divergencesJSON []byte

// divergence is a vector whose expected answer is not that of the reference node.
type divergence struct {
	File  string `json:"file"`
	Entry string `json:"entry"`
	// Reference says what the reference node does.
	Reference string `json:"reference"`
}

func committedSuite(t *testing.T) fstest.MapFS {
	t.Helper()
	return unpack(t, suiteArchive)
}

func unpack(t *testing.T, archive []byte) fstest.MapFS {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(archive))
	require.NoError(t, err)
	suite := fstest.MapFS{}
	for r := tar.NewReader(z); ; {
		header, err := r.Next()
		if errors.Is(err, io.EOF) {
			return suite
		}
		require.NoError(t, err)
		if header.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(r)
		require.NoError(t, err)
		suite[header.Name] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
}

func runnerScope(t *testing.T) scope {
	t.Helper()
	var s scope
	require.NoError(t, decodeStrict(runnerJSON, &s))
	return s
}

func noActuals(string, actuals) error { return nil }

// Every answer must be the expected one, except for the listed divergences. Those must
// still diverge, and the reference node must reject the object too.
func TestSuite(t *testing.T) {
	t.Parallel()
	expected := knownDivergences(t, false)
	notImplemented := checkSuite(t, committedSuite(t), runnerScope(t), expected)
	assert.Zero(t, notImplemented)
	for key, found := range expected {
		assert.True(t, found.Load(), "%s no longer diverges", key)
	}
}

// Scripts that call methods or substitute constants are not supported yet. Every
// other script must have the expected value and cost.
func TestEvaluation(t *testing.T) {
	t.Parallel()
	const parts = 16
	// unsupported is exact, so that a change that supports more scripts lowers it.
	const unsupported = 22253
	rules := committedSuite(t)
	maps.DeleteFunc(rules, func(name string, _ *fstest.MapFile) bool {
		return strings.HasPrefix(name, "vectors/") && name != "vectors/grading.json"
	})
	var suites [parts]fstest.MapFS
	for i := range suites {
		suites[i] = maps.Clone(rules)
	}
	vectors := unpack(t, evalArchive)
	for i, name := range slices.Sorted(maps.Keys(vectors)) {
		suites[i%parts][name] = vectors[name]
	}
	expected := knownDivergences(t, true)
	var notImplemented atomic.Int64
	t.Run("parts", func(t *testing.T) {
		t.Parallel()
		for i, suite := range suites {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				s := scope{Version: "v6", Tiers: []string{"eval"}, Cost: true}
				notImplemented.Add(int64(checkSuite(t, suite, s, expected)))
			})
		}
	})
	t.Cleanup(func() {
		assert.EqualValues(t, unsupported, notImplemented.Load())
		for key, found := range expected {
			assert.True(t, found.Load(), "%s no longer diverges", key)
		}
	})
}

// checkSuite fails for every answer that is neither the expected one nor a known
// divergence, which it marks as found. It returns how many were not implemented.
func checkSuite(t *testing.T, suite fstest.MapFS, s scope, divergences map[string]*atomic.Bool) int {
	t.Helper()
	res, err := run(suite, s, noActuals)
	require.NoError(t, err)
	require.NotNil(t, res)
	for _, slice := range res.Slices {
		for _, f := range slice.Red {
			if f.Dim == outcomeNotImplemented {
				continue
			}
			key := f.File + " " + f.Entry
			found := divergences[key]
			if !assert.NotNil(t, found, "%s: %s, expected %s, got %s", key, f.Dim, f.Expected, f.Got) {
				continue
			}
			assert.True(t, strings.HasPrefix(f.Got, outcomeErrored), "%s: got %s", key, f.Got)
			found.Store(true)
		}
	}
	return res.Totals.NotImplemented
}

// knownDivergences returns the listed vectors with scripts to run, or the others. The
// reference node must reject each of them.
func knownDivergences(t *testing.T, eval bool) map[string]*atomic.Bool {
	t.Helper()
	var divergences []divergence
	require.NoError(t, decodeStrict(divergencesJSON, &divergences))
	responses, err := conformance.Responses[struct {
		Name  string  `json:"name"`
		Error *string `json:"error"`
	}]("santa")
	require.NoError(t, err)
	rejected := map[string]bool{}
	for _, r := range responses {
		rejected[r.Name] = r.Error != nil
	}

	assert.Len(t, divergences, len(responses))
	expected := map[string]*atomic.Bool{}
	for _, d := range divergences {
		name := d.File + " " + d.Entry
		if strings.HasPrefix(d.File, "eval/") == eval {
			expected[name] = new(atomic.Bool)
		}
		assert.NotEmpty(t, d.Reference, name)
		assert.True(t, rejected[name], "%s: the reference node does not reject this", name)
	}
	return expected
}

func TestUnknownSchemaIsNotImplemented(t *testing.T) {
	t.Parallel()
	suite := committedSuite(t)
	for name := range suite {
		if strings.HasPrefix(name, "vectors/wire/") {
			delete(suite, name)
		}
	}
	suite["vectors/wire/v6/authored/New.json"] = &fstest.MapFile{
		Data: []byte(`{"schema":"santa-wire/v2","entries":[{"name":"a","kind":"Box","bytes_hex":"00"}]}`),
	}
	kept := actuals{}
	res, err := run(suite, runnerScope(t), func(_ string, a actuals) error {
		kept = a
		return nil
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, 1, res.Totals.NotImplemented)
	assert.Equal(t, 1, res.Totals.Red)
	assert.Equal(t, actuals{"a": {"error": outcomeNotImplemented}}, kept)
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	const vector = "vectors/wire/v6/authored/New.json"
	for name, change := range map[string]struct{ file, content string }{
		"limits":            {vector, `{"schema":"santa-wire/v1","limits":{"memory_mb":1,"wall_s":1},"entries":[{"name":"a","kind":"Box"}]}`},
		"repeated name":     {vector, `{"schema":"santa-wire/v1","entries":[{"name":"a","kind":"Box"},{"name":"a","kind":"Box"}]}`},
		"two kinds":         {vector, `{"schema":"santa-wire/v1","entries":[{"name":"a","kind":"Box"},{"name":"b","kind":"Constant"}]}`},
		"unknown grading":   {vector, `{"schema":"santa-wire/v1","grading":"new","entries":[{"name":"a","kind":"Box"}]}`},
		"misplaced file":    {"vectors/wire/New.json", `{}`},
		"unknown rules":     {"vectors/grading.json", `{"schema":"santa-grading/v2"}`},
		"unknown rule key":  {"vectors/grading.json", `{"schema":"santa-grading/v1","new":1}`},
		"unknown selection": {"oracle/selection.json", `{"schema":"santa-oracle-selection/v2"}`},
		"wrong verdict": {"oracle/more.json", `{"schema":"santa-oracle-grading/v1","cases":[
			{"name":"a","label":"wire","entry":{"bytes_hex":"00"},"actual":{"bytes_hex":"00"},"verdict":{"outcome":"panicked"}}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			suite := committedSuite(t)
			suite[change.file] = &fstest.MapFile{Data: []byte(change.content)}
			_, err := run(suite, runnerScope(t), noActuals)
			require.Error(t, err)
		})
	}
}

func TestFailuresAreAnswers(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"kind":"Box","bytes_hex":"zz"}`, `{"kind":"Box","bytes_hex":""}`} {
		assert.Equal(t, outcomeErrored, answerWire(json.RawMessage(raw))["error"])
	}
	assert.Equal(t, outcomeNotImplemented, answerWire(json.RawMessage(`{"kind":"Header"}`))["error"])

	assert.Equal(t, outcomeErrored, answerChain(json.RawMessage(`{"kind":1}`))["error"])
	for kind := range chainKinds {
		raw := json.RawMessage(`{"kind":"` + kind + `","payload":[]}`)
		assert.Equal(t, outcomeErrored, answerChain(raw)["error"], kind)
	}
	assert.Equal(t, outcomeNotImplemented, answerChain(json.RawMessage(`{"kind":"new"}`))["error"])

	for _, raw := range []string{
		`{"kind":1}`,
		`{"kind":"avl_prove"}`,
		`{"kind":"avl_prove","settings":{"key_length":1},"payload":{"gen_proof_after":[0]}}`,
		`{"kind":"avl_prove","settings":{"key_length":1},"payload":{"operations":[{"tag":"Remove","key_hex":"01"}]}}`,
		`{"kind":"avl_verify","payload":{"operations":[{"tag":"new"}]}}`,
	} {
		assert.Equal(t, outcomeErrored, answerTree(json.RawMessage(raw))["error"], raw)
	}
	assert.Equal(t, outcomeNotImplemented, answerTree(json.RawMessage(`{"kind":"new"}`))["error"])
}

func TestGradeWritesResults(t *testing.T) {
	t.Parallel()
	dir, out := t.TempDir(), filepath.Join(t.TempDir(), "new", "out")
	require.NoError(t, os.CopyFS(dir, committedSuite(t)))
	var summary strings.Builder
	require.NoError(t, grade(t.Context(), dir, out, &summary))
	assert.Contains(t, summary.String(), "eval: not supported")
	data, err := os.ReadFile(filepath.Join(out, "results.json"))
	require.NoError(t, err)
	var res results
	require.NoError(t, json.Unmarshal(data, &res))
	assert.Nil(t, res.Santa)
	files := 0
	for _, slice := range res.Slices {
		for _, name := range slice.Files {
			files++
			assert.FileExists(t, filepath.Join(out, "actuals", filepath.FromSlash(name)))
		}
	}
	assert.NotZero(t, files)

	// A failed run leaves nothing of the last one.
	require.NoError(t, os.Remove(filepath.Join(dir, "oracle", "selection.json")))
	require.Error(t, grade(t.Context(), dir, out, io.Discard))
	assert.NoFileExists(t, filepath.Join(out, "results.json"))
	assert.NoDirExists(t, filepath.Join(out, "actuals"))
}

func TestOutputCannotOverlapSuite(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	suite := filepath.Join(parent, "suite")
	require.NoError(t, os.MkdirAll(filepath.Join(suite, "vectors"), 0o700))
	link := filepath.Join(parent, "link")
	require.NoError(t, os.Symlink(suite, link))
	for _, out := range []string{suite, parent, link, filepath.Join(suite, "vectors", "out"), filepath.Join(link, "oracle")} {
		_, _, err := checkDirs(suite, out)
		require.Error(t, err, out)
	}
	linked, out := filepath.Join(parent, "linked"), filepath.Join(parent, "out")
	require.NoError(t, os.MkdirAll(filepath.Join(out, "actuals"), 0o700))
	require.NoError(t, os.Mkdir(linked, 0o700))
	require.NoError(t, os.Symlink(filepath.Join(out, "actuals"), filepath.Join(linked, "vectors")))
	_, _, err := checkDirs(linked, out)
	require.Error(t, err)

	for _, out := range []string{filepath.Join(suite, ".santa", "out"), filepath.Join(parent, "out")} {
		_, _, err := checkDirs(suite, out)
		require.NoError(t, err, out)
	}
}
