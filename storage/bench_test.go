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
	"encoding/binary"
	"expvar"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// The benchmarks use entries shaped like nodes of the state tree: a random
// 33-byte key and a value of 160 bytes. ERGO_NODE_BENCH_ENTRIES sets how many
// there are; 10,000,000 gives about 2 GB, the size of the mainnet UTXO set.
const (
	benchKeySize    = 33
	benchValueSize  = 160
	benchBlockNodes = 2000
)

func benchEntries(b *testing.B) uint64 {
	b.Helper()
	s := os.Getenv("ERGO_NODE_BENCH_ENTRIES")
	if s == "" {
		return 100_000
	}
	n, err := strconv.ParseUint(s, 10, 32)
	require.NoError(b, err)
	return n
}

// benchKey spreads consecutive numbers over the key space, as hashes are.
func benchKey(n uint64) []byte {
	key := make([]byte, benchKeySize)
	key[0] = 0x20
	r := rand.New(rand.NewPCG(n, 0)) //nolint:gosec // not for security
	for i := 1; i < benchKeySize; i += 8 {
		binary.BigEndian.PutUint64(key[i:], r.Uint64())
	}
	return key
}

func benchValue(r *rand.Rand) []byte {
	value := make([]byte, benchValueSize)
	for i := 0; i < benchValueSize; i += 8 {
		binary.BigEndian.PutUint64(value[i:], r.Uint64())
	}
	return value
}

func benchDB(b *testing.B, entries uint64) *Badger {
	b.Helper()
	db, err := Open(b.TempDir(), Options{NoSync: true})
	require.NoError(b, err)
	b.Cleanup(func() { require.NoError(b, db.Close()) })
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // not for security
	for n := uint64(0); n < entries; {
		batch := db.NewBatch()
		for range min(20_000, entries-n) {
			batch.Put(benchKey(n), benchValue(r))
			n++
		}
		require.NoError(b, batch.Commit())
	}
	return db
}

// tableBytes estimates how much Badger has written to its sorted files so far:
// the output of compactions, plus the entries put in memory tables, which stand
// in for the files that those tables are flushed to. The write-ahead log is not
// included.
func tableBytes(b *testing.B) int64 {
	b.Helper()
	l0, ok := expvar.Get("badger_write_bytes_l0").(*expvar.Int)
	require.True(b, ok)
	total := l0.Value()
	levels, ok := expvar.Get("badger_write_bytes_compaction").(*expvar.Map)
	require.True(b, ok)
	levels.Do(func(kv expvar.KeyValue) {
		if v, ok := kv.Value.(*expvar.Int); ok {
			total += v.Value()
		}
	})
	return total
}

// BenchmarkWriteBlock replaces the state entries that one block changes.
func BenchmarkWriteBlock(b *testing.B) {
	entries := benchEntries(b)
	db := benchDB(b, entries)
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // not for security
	before := tableBytes(b)
	b.ResetTimer()
	for b.Loop() {
		batch := db.NewBatch()
		for range benchBlockNodes {
			batch.Put(benchKey(r.Uint64N(entries)), benchValue(r))
		}
		require.NoError(b, batch.Commit())
	}
	b.StopTimer()
	written := float64(b.N) * benchBlockNodes * (benchKeySize + benchValueSize)
	b.ReportMetric(float64(tableBytes(b)-before)/written, "est-table-bytes/byte")
}

func BenchmarkRandomRead(b *testing.B) {
	entries := benchEntries(b)
	db := benchDB(b, entries)
	s, err := db.Snapshot()
	require.NoError(b, err)
	defer s.Close()
	r := rand.New(rand.NewPCG(5, 6)) //nolint:gosec // not for security
	b.ResetTimer()
	for b.Loop() {
		_, err := s.Get(benchKey(r.Uint64N(entries)))
		require.NoError(b, err)
	}
}
