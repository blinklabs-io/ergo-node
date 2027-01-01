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

package state_test

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/ledger"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/state"
	"github.com/blinklabs-io/ergo-node/storage"
	"github.com/stretchr/testify/require"
)

// The crash test runs this test binary again as a child that applies and undoes blocks
// until it is killed. It must not run in parallel with other tests; see the one of
// package storage.
const crashDirEnv = "ERGO_NODE_TEST_CRASH_DIR"

func TestMain(m *testing.M) {
	if os.Getenv(crashDirEnv) != "" {
		// Failures of the helpers below need a test to report them.
		os.Args = []string{os.Args[0], "-test.run=^TestCrashChild$", "-test.timeout=1m"}
	}
	os.Exit(m.Run())
}

func openDir(t *testing.T, dir string) (*storage.Badger, *state.UTXO) {
	t.Helper()
	db, err := storage.Open(dir, storage.Options{NoSync: true})
	require.NoError(t, err)
	return db, open(t, db, params.Devnet(), state.DefaultKeepVersions)
}

// The boxes of this chain only depend on its height, so that the parent knows them.
func heightChanges(height int32) *ledger.BoxChanges {
	m := newMaker(7)
	c := &ledger.BoxChanges{}
	for range height {
		c = m.changes()
	}
	return c
}

func TestCrashChild(t *testing.T) { //nolint:paralleltest // see above
	dir := os.Getenv(crashDirEnv)
	if dir == "" {
		t.Skip("only for TestKilled")
	}
	_, u := openDir(t, dir)
	ids := map[int32]crypto.Digest{0: {}, u.Version().Height: u.Version().ID}
	for {
		version := u.Version()
		if back := version.Height - 1 - rand.Int32N(5); rand.IntN(6) == 0 { //nolint:gosec // any will do
			if id, ok := ids[back]; ok {
				require.NoError(t, u.Rollback(id, nil))
			}
		} else {
			c := heightChanges(version.Height + 1)
			h := child(t, u, c, rand.Uint64()) //nolint:gosec // any will do
			_, err := u.Apply(h, c, nil)
			require.NoError(t, err)
			ids[h.Height] = h.ID
		}
		version = u.Version()
		fmt.Printf("at %d %x\n", version.Height, version.Digest)
	}
}

func TestKilled(t *testing.T) { //nolint:paralleltest // see above
	dir := t.TempDir()
	for range 5 {
		//nolint:gosec // runs this test binary
		cmd := exec.CommandContext(t.Context(), os.Args[0])
		cmd.Env = append(os.Environ(), crashDirEnv+"="+dir)
		out, err := cmd.StdoutPipe()
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		lines := bufio.NewScanner(out)
		require.True(t, lines.Scan(), "child stopped early")
		timer := time.AfterFunc(time.Duration(rand.IntN(60))*time.Millisecond, func() { //nolint:gosec // any will do
			_ = cmd.Process.Kill()
		})
		last := lines.Text()
		for lines.Scan() {
			require.Regexp(t, "^at ", lines.Text())
			last = lines.Text()
		}
		require.Error(t, cmd.Wait())
		timer.Stop()

		db, u := openDir(t, dir)
		var height int32
		var digest string
		_, err = fmt.Sscanf(last, "at %d %s", &height, &digest)
		require.NoError(t, err)
		version := u.Version()
		// One more block can have been applied, or up to five undone, without a report.
		if version.Height == height {
			require.Equal(t, digest, hex.EncodeToString(version.Digest[:]))
		} else {
			require.LessOrEqual(t, version.Height, height+1)
			require.GreaterOrEqual(t, version.Height, height-5)
		}
		requireWholeTree(t, db, u)
		// What was written undoes blocks back to the same state.
		for u.Version().Height > max(0, version.Height-5) {
			require.NoError(t, u.Rollback(parentOf(t, u, db), nil))
			requireWholeTree(t, db, u)
		}
		require.NoError(t, db.Close())
	}
}

// parentOf reads the version before the last one.
func parentOf(t *testing.T, u *state.UTXO, db storage.DB) crypto.Digest {
	t.Helper()
	s, err := db.Snapshot()
	require.NoError(t, err)
	defer s.Close()
	data, err := storage.GetParts(s, storage.StateUndo(uint32(u.Version().Height))) //nolint:gosec // positive
	require.NoError(t, err)
	return crypto.Digest(data[:crypto.DigestSize])
}

// requireWholeTree checks that the database has the nodes of the tree and no others, and
// the boxes that belong to the height.
func requireWholeTree(t *testing.T, db storage.DB, u *state.UTXO) {
	t.Helper()
	version := u.Version()
	m := newMaker(7)
	for range version.Height {
		m.changes()
	}
	view, err := u.View()
	require.NoError(t, err)
	defer view.Close()
	for id, want := range m.boxes {
		got, err := view.Box(id)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	nodes := 0
	nodePrefix := storage.StateNodeKey(crypto.Digest{})[0]
	for key := range maps.Keys(contents(t, db)) {
		if key[0] == nodePrefix {
			nodes++
		}
	}
	// The genesis boxes and the lowest end of the tree are leaves too.
	leaves := len(m.boxes) + 3 + 1
	require.Equal(t, 2*leaves-1, nodes)
}
