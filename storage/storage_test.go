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
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openMemory(t *testing.T) *Badger {
	t.Helper()
	db, err := OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

func openDir(t *testing.T, dir string) *Badger {
	t.Helper()
	db, err := Open(dir, Options{memTableSize: smallMemTable})
	require.NoError(t, err)
	return db
}

// smallMemTable lowers Badger's transaction limit to about 13,000 entries, so
// that tests reach it quickly.
const smallMemTable = 8 << 20

func put(t *testing.T, db DB, pairs ...string) {
	t.Helper()
	b := db.NewBatch()
	for i := 0; i < len(pairs); i += 2 {
		b.Put([]byte(pairs[i]), []byte(pairs[i+1]))
	}
	require.NoError(t, b.Commit())
}

func snapshot(t *testing.T, db DB) Snapshot {
	t.Helper()
	s, err := db.Snapshot()
	require.NoError(t, err)
	t.Cleanup(s.Close)
	return s
}

func scan(t *testing.T, s Snapshot, r Range) []string {
	t.Helper()
	var out []string
	for e, err := range s.Scan(r) {
		require.NoError(t, err)
		out = append(out, string(e.Key)+"="+string(e.Value))
	}
	return out
}

func TestBatchAppliesInOrder(t *testing.T) {
	t.Parallel()
	db := openMemory(t)
	put(t, db, "a", "1", "b", "1")

	b := db.NewBatch()
	b.Delete([]byte("a"))
	b.Put([]byte("b"), []byte("2"))
	b.Put([]byte("c"), []byte("1"))
	b.Delete([]byte("c"))
	b.Put([]byte("d"), nil)
	before := snapshot(t, db)
	require.NoError(t, b.Commit())
	after := snapshot(t, db)

	assert.Equal(t, []string{"a=1", "b=1"}, scan(t, before, Range{}))
	assert.Equal(t, []string{"b=2", "d="}, scan(t, after, Range{}))
	_, err := after.Get([]byte("a"))
	require.ErrorIs(t, err, ErrNotFound)
	v, err := after.Get([]byte("d"))
	require.NoError(t, err)
	assert.Empty(t, v)
}

func TestBatchRejectsReservedAndEmptyKeys(t *testing.T) {
	t.Parallel()
	db := openMemory(t)
	for _, key := range [][]byte{nil, {}, {0}, {0, 1}, []byte("!badger!x")} {
		b := db.NewBatch()
		b.Put([]byte("k"), []byte("v"))
		b.Put(key, []byte("v"))
		require.ErrorIs(t, b.Commit(), ErrInvalidKey, "%q", key)
	}
	assert.Empty(t, scan(t, snapshot(t, db), Range{}))
}

func TestScan(t *testing.T) {
	t.Parallel()
	const all = "a=,b\x00=,b\x01=,b\xff=,b\xff\xff=,c=,\xff\xff="
	tests := []struct {
		name string
		r    Range
		want string
	}{
		{"everything", Range{}, all},
		{"prefix", Range{Prefix: []byte("b")}, "b\x00=,b\x01=,b\xff=,b\xff\xff="},
		{"from start", Range{Prefix: []byte("b"), Start: []byte("b\x01")}, "b\x01=,b\xff=,b\xff\xff="},
		{"from missing start", Range{Prefix: []byte("b"), Start: []byte("b\x02")}, "b\xff=,b\xff\xff="},
		{"start before prefix", Range{Prefix: []byte("b"), Start: []byte("a")}, "b\x00=,b\x01=,b\xff=,b\xff\xff="},
		{"start after prefix", Range{Prefix: []byte("b"), Start: []byte("c")}, ""},
		{"no match", Range{Prefix: []byte("bb")}, ""},
		{"reverse everything", Range{Reverse: true}, "\xff\xff=,c=,b\xff\xff=,b\xff=,b\x01=,b\x00=,a="},
		{"reverse prefix", Range{Prefix: []byte("b"), Reverse: true}, "b\xff\xff=,b\xff=,b\x01=,b\x00="},
		{"reverse from start", Range{Prefix: []byte("b"), Start: []byte("b\x01"), Reverse: true}, "b\x01=,b\x00="},
		{"reverse from missing start", Range{Prefix: []byte("b"), Start: []byte("b\x02"), Reverse: true}, "b\x01=,b\x00="},
		{"reverse start before prefix", Range{Prefix: []byte("b"), Start: []byte("a"), Reverse: true}, ""},
		{"reverse start after prefix", Range{Prefix: []byte("b"), Start: []byte("c"), Reverse: true}, "b\xff\xff=,b\xff=,b\x01=,b\x00="},
		{"empty start", Range{Prefix: []byte("b"), Start: []byte{}}, "b\x00=,b\x01=,b\xff=,b\xff\xff="},
		{"reverse empty start", Range{Start: []byte{}, Reverse: true}, ""},
		{"reverse prefix empty start", Range{Prefix: []byte("b"), Start: []byte{}, Reverse: true}, ""},
		{"reverse unbounded prefix", Range{Prefix: []byte("\xff"), Reverse: true}, "\xff\xff="},
	}
	fill := func(db DB) {
		put(t, db, "c", "", "b\xff\xff", "", "a", "", "b\x01", "", "\xff\xff", "", "b\x00", "", "b\xff", "")
	}
	check := func(t *testing.T, db DB) {
		t.Helper()
		s := snapshot(t, db)
		for _, tt := range tests {
			got := bytes.Join(func() (out [][]byte) {
				for _, e := range scan(t, s, tt.r) {
					out = append(out, []byte(e))
				}
				return out
			}(), []byte(","))
			assert.Equal(t, tt.want, string(got), tt.name)
		}
	}
	t.Run("in memory table", func(t *testing.T) {
		t.Parallel()
		db := openMemory(t)
		fill(db)
		check(t, db)
	})
	// Reopening moves the entries from the memory table to sorted files, which
	// Badger selects by prefix.
	t.Run("on disk", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db := openDir(t, dir)
		fill(db)
		require.NoError(t, db.Close())
		db = openDir(t, dir)
		s, err := db.Snapshot()
		require.NoError(t, err)
		s.Close()
		check(t, db)
		t.Cleanup(func() { assert.NoError(t, db.Close()) })
	})
}

func TestScanStopsEarly(t *testing.T) {
	t.Parallel()
	db := openMemory(t)
	put(t, db, "a", "", "b", "", "c", "")
	n := 0
	for _, err := range snapshot(t, db).Scan(Range{}) {
		require.NoError(t, err)
		n++
		if n == 2 {
			break
		}
	}
	assert.Equal(t, 2, n)
}

// largeBatch holds more entries than one Badger transaction accepts.
func largeBatch(db DB, generation uint32) Batch {
	b := db.NewBatch()
	for i := range uint32(largeBatchSize) {
		b.Put(largeKey(i), binary.BigEndian.AppendUint32(nil, generation))
	}
	return b
}

const largeBatchSize = 30_000

func largeKey(i uint32) []byte {
	return binary.BigEndian.AppendUint32([]byte("large"), i)
}

// largeGeneration returns the value shared by every entry of largeBatch.
func largeGeneration(t *testing.T, db DB) uint32 {
	t.Helper()
	s, err := db.Snapshot()
	require.NoError(t, err)
	defer s.Close()
	values := map[uint32]int{}
	for e, err := range s.Scan(Range{Prefix: []byte("large")}) {
		require.NoError(t, err)
		values[binary.BigEndian.Uint32(e.Value)]++
	}
	if len(values) == 0 {
		return 0
	}
	require.Len(t, values, 1, "batch applied in part")
	for generation, n := range values {
		require.Equal(t, largeBatchSize, n, "batch applied in part")
		return generation
	}
	return 0
}

func TestBatchLargerThanATransaction(t *testing.T) {
	t.Parallel()
	db := openDir(t, t.TempDir())
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.Less(t, db.db.MaxBatchCount(), int64(largeBatchSize))

	require.NoError(t, largeBatch(db, 1).Commit())
	old := snapshot(t, db)
	require.NoError(t, largeBatch(db, 2).Commit())
	assert.Equal(t, uint32(2), largeGeneration(t, db))
	v, err := old.Get(largeKey(0))
	require.NoError(t, err)
	assert.Equal(t, uint32(1), binary.BigEndian.Uint32(v), "open snapshot changed")
	assert.Zero(t, journalEntries(t, db))
}

func journalEntries(t *testing.T, db *Badger) int {
	t.Helper()
	n := 0
	require.NoError(t, db.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.IteratorOptions{Prefix: []byte{metaPrefix}})
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			if !bytes.Equal(it.Item().Key(), schemaKey) {
				n++
			}
		}
		return nil
	}))
	return n
}

// A failure while a journaled batch is being applied leaves a partial state in
// the running process, which must not be readable.
// Badger rejects a long key only when it is applied, which is too late for a
// journaled batch.
func TestKeyLengthLimitInLargeBatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := openDir(t, dir)
	commit := func(last []byte) error {
		b := db.NewBatch()
		for i := range uint32(30_000) {
			b.Put(BestChainKey(i), nil)
		}
		b.Put(last, []byte("v"))
		return b.Commit()
	}
	longest := bytes.Repeat([]byte("k"), 65_000)
	require.ErrorIs(t, commit(append(longest, 'k')), ErrInvalidKey)
	require.NoError(t, db.Close())

	db = openDir(t, dir)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.Empty(t, scan(t, snapshot(t, db), Range{}))
	require.NoError(t, commit(longest))
	got, err := snapshot(t, db).Get(longest)
	require.NoError(t, err)
	require.Equal(t, "v", string(got))
}

func TestFailedApplyBlocksUseUntilReopened(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := openDir(t, dir)
	require.NoError(t, largeBatch(db, 1).Commit())
	errDisk := errors.New("disk failure")
	db.testHook = func(s step) error {
		if s == stepPartApplied {
			return errDisk
		}
		return nil
	}
	require.ErrorIs(t, largeBatch(db, 2).Commit(), errDisk)
	_, err := db.Snapshot()
	require.ErrorIs(t, err, ErrIncomplete)
	b := db.NewBatch()
	b.Put([]byte("k"), nil)
	require.ErrorIs(t, b.Commit(), ErrIncomplete)
	require.NoError(t, db.Close())

	db = openDir(t, dir)
	assert.Equal(t, uint32(2), largeGeneration(t, db))
	require.NoError(t, db.Close())
}

// Badger moves large values to its value log, where deleted ones keep their
// space, so the journal must split them.
func TestJournalSplitsLargeValues(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := openDir(t, dir)
	large := bytes.Repeat([]byte("0123456789abcdef!"), 2<<20/17)
	b := db.NewBatch()
	b.Put([]byte("a"), large)
	for i := range uint32(30_000) {
		b.Put(BestChainKey(i), nil)
	}
	b.Put([]byte("z"), large)
	errStop := errors.New("stop")
	largest := int64(0)
	db.testHook = func(s step) error {
		if s != stepMarked {
			return nil
		}
		assert.NoError(t, db.db.View(func(txn *badger.Txn) error {
			it := txn.NewIterator(badger.IteratorOptions{Prefix: journalChunkPrefix})
			defer it.Close()
			for it.Rewind(); it.Valid(); it.Next() {
				largest = max(largest, it.Item().ValueSize())
			}
			return nil
		}))
		return errStop
	}
	require.ErrorIs(t, b.Commit(), errStop)
	require.Positive(t, largest)
	require.LessOrEqual(t, largest, int64(journalChunkSize))
	require.NoError(t, db.Close())

	db = openDir(t, dir)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	s := snapshot(t, db)
	for _, key := range []string{"a", "z"} {
		got, err := s.Get([]byte(key))
		require.NoError(t, err)
		require.True(t, bytes.Equal(large, got), key)
	}
	_, err := s.Get(BestChainKey(29_999))
	require.NoError(t, err)
}

func TestSnapshotOfClosedDatabase(t *testing.T) {
	t.Parallel()
	db, err := OpenMemory()
	require.NoError(t, err)
	require.NoError(t, db.Close())
	_, err = db.Snapshot()
	require.Error(t, err)
}

func TestSchema(t *testing.T) {
	t.Parallel()
	setRaw := func(t *testing.T, dir string, key, value []byte) {
		t.Helper()
		raw, err := badger.Open(badger.DefaultOptions(dir).WithLogger(nil))
		require.NoError(t, err)
		require.NoError(t, raw.Update(func(txn *badger.Txn) error {
			return txn.Set(key, value)
		}))
		require.NoError(t, raw.Close())
	}
	version := func(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

	t.Run("reopens", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db := openDir(t, dir)
		put(t, db, "a", "1")
		require.NoError(t, db.Close())
		db = openDir(t, dir)
		assert.Equal(t, []string{"a=1"}, scan(t, snapshot(t, db), Range{}))
		t.Cleanup(func() { assert.NoError(t, db.Close()) })
	})
	for name, value := range map[string][]byte{
		"newer":     version(SchemaVersion + 1),
		"older":     version(SchemaVersion - 1),
		"malformed": []byte("1"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			require.NoError(t, openDir(t, dir).Close())
			setRaw(t, dir, schemaKey, value)
			_, err := Open(dir, Options{})
			require.ErrorIs(t, err, ErrSchema)
			require.ErrorContains(t, err, dir)
		})
	}
	t.Run("not a node database", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		setRaw(t, dir, []byte("k"), []byte("v"))
		_, err := Open(dir, Options{})
		require.ErrorIs(t, err, ErrSchema)
	})
}

func TestDirectoryIsLocked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := openDir(t, dir)
	_, err := Open(dir, Options{})
	require.Error(t, err)
	require.NoError(t, db.Close())
}
