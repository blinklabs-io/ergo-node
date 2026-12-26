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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDifference(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{"created with 2 bytes"}, difference(nil, []byte("a\n")))
	assert.Equal(t, []string{"unchanged"}, difference([]byte("a\n"), []byte("a\n")))
	assert.Equal(
		t,
		[]string{"line 2 differs from byte 3 (4 bytes, was 3)", "line 3 added"},
		difference([]byte("same\nabc"), []byte("same\nabXY\nnew")),
	)
	assert.Equal(
		t,
		[]string{"line 2 removed"},
		difference([]byte("same\nold"), []byte("same")),
	)
}

func TestReplaceNeverWritesIntoTheOldFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path, old := filepath.Join(dir, "fixture"), filepath.Join(dir, "old")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	// A second link still shows the old file's content after the swap.
	require.NoError(t, os.Link(path, old))

	require.NoError(t, replace(path, []byte("after")))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "after", string(got))
	got, err = os.ReadFile(old)
	require.NoError(t, err)
	assert.Equal(t, "before", string(got))
}

func TestFailedWriteLeavesNoTemporaryFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// A directory cannot be replaced by a file, so the rename fails.
	path := filepath.Join(dir, "fixture")
	require.NoError(t, os.Mkdir(path, 0o700))

	require.Error(t, writeFile(path, []byte("after")))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "fixture", entries[0].Name())
}
