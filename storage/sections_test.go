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
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSections(t *testing.T) {
	t.Parallel()
	onDisk := openDir(t, t.TempDir())
	t.Cleanup(func() { assert.NoError(t, onDisk.Close()) })
	for name, db := range map[string]*Badger{"disk": onDisk, "memory": openMemory(t)} {
		id := [32]byte{1}
		neighbor := [32]byte{1, 31: 1}
		b := db.NewBatch()
		PutSection(b, 102, neighbor, []byte("neighbor"))
		require.NoError(t, b.Commit())
		// Shrinking a section leaves unused parts behind, which must not be read.
		for _, size := range []int{
			3*sectionPartSize + 1, 3 * sectionPartSize, sectionPartSize + 1, sectionPartSize, 1, 0,
		} {
			want := bytes.Repeat([]byte("0123456789abcdef!"), size/17+1)[:size]
			b := db.NewBatch()
			PutSection(b, 102, id, want)
			require.NoError(t, b.Commit())
			got, err := GetSection(snapshot(t, db), 102, id)
			require.NoError(t, err)
			require.True(t, bytes.Equal(want, got), "%s: %d bytes", name, size)
		}
		_, err := GetSection(snapshot(t, db), 101, id)
		require.ErrorIs(t, err, ErrNotFound)

		b = db.NewBatch()
		require.NoError(t, DeleteSection(snapshot(t, db), b, 102, id))
		require.NoError(t, b.Commit())
		_, err = GetSection(snapshot(t, db), 102, id)
		require.ErrorIs(t, err, ErrNotFound)
		require.Empty(t, scan(t, snapshot(t, db), Range{Prefix: sectionPrefixOf(102, id)}))
		got, err := GetSection(snapshot(t, db), 102, neighbor)
		require.NoError(t, err)
		require.Equal(t, "neighbor", string(got))
	}
}

func TestIncompleteSection(t *testing.T) {
	t.Parallel()
	db := openMemory(t)
	id := [32]byte{1}
	b := db.NewBatch()
	PutSection(b, 102, id, make([]byte, 2*sectionPartSize))
	b.Delete(SectionKey(102, id, 1))
	PutSection(b, 104, id, []byte{})
	b.Put(SectionKey(104, id, 0), []byte{1})
	require.NoError(t, b.Commit())
	for _, typeID := range []byte{102, 104} {
		_, err := GetSection(snapshot(t, db), typeID, id)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNotFound)
	}
}

// Badger only logs a failure to sync or read its value log, so no value may be
// large enough to go there.
func TestValueSizeLimit(t *testing.T) {
	t.Parallel()
	onDisk := openDir(t, t.TempDir())
	t.Cleanup(func() { assert.NoError(t, onDisk.Close()) })
	for name, db := range map[string]*Badger{"disk": onDisk, "memory": openMemory(t)} {
		for _, filler := range []uint32{0, largeBatchSize} {
			commit := func(size int) error {
				b := db.NewBatch()
				for i := range filler {
					b.Put(BestChainKey(i), nil)
				}
				b.Put([]byte("k"), make([]byte, size))
				return b.Commit()
			}
			require.ErrorIs(t, commit(MaxValueSize+1), ErrValueTooLarge, name)
			require.NoError(t, commit(MaxValueSize), name)
		}
		require.NoError(t, db.db.View(func(txn *badger.Txn) error {
			item, err := txn.Get([]byte("k"))
			if err != nil {
				return err
			}
			// Badger reports an exact size only for a value outside its value log.
			assert.Equal(t, int64(MaxValueSize), item.ValueSize(), name)
			return nil
		}))
		vlogSize := func() int64 { _, n := db.db.Size(); return n }
		assert.Less(t, vlogSize(), int64(MaxValueSize), name)
	}
}
