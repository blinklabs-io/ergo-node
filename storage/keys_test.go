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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The formats are what existing databases contain. Changing one requires a new
// SchemaVersion.
func TestKeyFormats(t *testing.T) {
	t.Parallel()
	id := [32]byte{0xaa, 31: 0xbb}
	tail := append([]byte{0xaa}, append(make([]byte, 30), 0xbb)...)
	for name, tt := range map[string]struct {
		got  []byte
		want []byte
	}{
		"section":        {SectionKey(101, id, 0x01020304), append(append([]byte{1, 101}, tail...), 1, 2, 3, 4)},
		"header info":    {HeaderInfoKey(id), append([]byte{2}, tail...)},
		"height":         {HeightKey(0x01020304, id), append([]byte{3, 1, 2, 3, 4}, tail...)},
		"height prefix":  {HeightPrefix(0x01020304), []byte{3, 1, 2, 3, 4}},
		"best chain":     {BestChainKey(0x01020304), []byte{4, 1, 2, 3, 4}},
		"chain metadata": {ChainMetaKey("tip"), []byte("\x05tip")},
		"state metadata": {StateMetaKey("version"), []byte("\x10version")},
	} {
		assert.Equal(t, tt.want, tt.got, name)
	}
}

func TestHeightKeysAreInHeightOrder(t *testing.T) {
	t.Parallel()
	db := openMemory(t)
	b := db.NewBatch()
	for _, h := range []uint32{256, 1, 70_000, 255} {
		b.Put(BestChainKey(h), nil)
	}
	require.NoError(t, b.Commit())
	var got []byte
	for e, err := range snapshot(t, db).Scan(Range{Prefix: []byte{bestChainPrefix}}) {
		require.NoError(t, err)
		got = append(got, e.Key[1:]...)
	}
	assert.Equal(t, []byte{0, 0, 0, 1, 0, 0, 0, 255, 0, 0, 1, 0, 0, 1, 0x11, 0x70}, got)
}
