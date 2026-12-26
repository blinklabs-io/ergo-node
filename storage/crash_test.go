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

package storage

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The crash tests run this test binary again as a child that writes to a
// database until it is killed. They must not run in parallel with other tests:
// between fork and exec a child shares every open file of this process,
// including Badger's directory locks, so a database another test has just
// closed can still be locked when that test reopens it.
const (
	childDirEnv  = "ERGO_NODE_TEST_CRASH_DIR"
	childStepEnv = "ERGO_NODE_TEST_CRASH_STEP"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(childDirEnv); dir != "" {
		if err := crashChild(dir, os.Getenv(childStepEnv)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func killSelf() {
	p, err := os.FindProcess(os.Getpid())
	if err == nil {
		err = p.Kill()
	}
	if err != nil {
		panic(err)
	}
	select {}
}

// crashChild writes a large batch and dies at the given step of it. Without a
// step it writes small batches, reporting each, until the parent kills it.
func crashChild(dir, at string) error {
	db, err := Open(dir, Options{memTableSize: smallMemTable})
	if err != nil {
		return err
	}
	if at != "" {
		want, err := strconv.Atoi(at)
		if err != nil {
			return err
		}
		db.testHook = func(s step) error {
			if s == step(want) {
				fmt.Print(at)
				killSelf()
			}
			return nil
		}
		return largeBatch(db, 2).Commit()
	}
	s, err := db.Snapshot()
	if err != nil {
		return err
	}
	var generation uint32
	if v, err := s.Get(smallKey(0)); err == nil {
		generation = binary.BigEndian.Uint32(v)
	}
	s.Close()
	for {
		generation++
		b := db.NewBatch()
		for i := range byte(smallBatchSize) {
			b.Put(smallKey(i), binary.BigEndian.AppendUint32(nil, generation))
		}
		if err := b.Commit(); err != nil {
			return err
		}
		fmt.Println(generation)
	}
}

const smallBatchSize = 100

func smallKey(i byte) []byte { return []byte{'s', i} }

func child(t *testing.T, dir, at string) *exec.Cmd {
	t.Helper()
	//nolint:gosec // runs this test binary
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), childDirEnv+"="+dir, childStepEnv+"="+at)
	cmd.Stderr = os.Stderr
	return cmd
}

func TestKilledWhileCommitting(t *testing.T) {
	dir := t.TempDir()
	for round := range 8 {
		cmd := child(t, dir, "")
		out, err := cmd.StdoutPipe()
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		lines := bufio.NewScanner(out)
		var reported uint64
		for range 1 + round*7 {
			require.True(t, lines.Scan(), "child stopped early")
		}
		require.NoError(t, cmd.Process.Kill())
		// The child may have reported more before it died.
		for ok := true; ok; ok = lines.Scan() {
			if n, err := strconv.ParseUint(lines.Text(), 10, 32); err == nil {
				reported = n
			}
		}
		require.Error(t, cmd.Wait())

		db := openDir(t, dir)
		s, err := db.Snapshot()
		require.NoError(t, err)
		first, err := s.Get(smallKey(0))
		require.NoError(t, err)
		assert.GreaterOrEqual(t, uint64(binary.BigEndian.Uint32(first)), reported, "committed batch lost")
		for i := range byte(smallBatchSize) {
			v, err := s.Get(smallKey(i))
			require.NoError(t, err)
			require.Equal(t, first, v, "batch applied in part")
		}
		s.Close()
		require.NoError(t, db.Close())
	}
}

func TestKilledAtEachStepOfALargeBatch(t *testing.T) {
	for at, want := range map[step]uint32{
		stepPartJournaled: 1,
		stepJournaled:     1,
		stepMarked:        2,
		stepPartApplied:   2,
		stepApplied:       2,
		stepUnmarked:      2,
	} {
		t.Run(strconv.Itoa(int(at)), func(t *testing.T) {
			dir := t.TempDir()
			db := openDir(t, dir)
			require.NoError(t, largeBatch(db, 1).Commit())
			require.NoError(t, db.Close())

			// The child reports the step just before it dies. Other failures exit
			// without a report.
			reached, err := child(t, dir, strconv.Itoa(int(at))).Output()
			require.Error(t, err)
			require.Equal(t, strconv.Itoa(int(at)), string(reached))

			db = openDir(t, dir)
			assert.Equal(t, want, largeGeneration(t, db))
			assert.Zero(t, journalEntries(t, db), "journal left behind")
			require.NoError(t, db.Close())
		})
	}
}
