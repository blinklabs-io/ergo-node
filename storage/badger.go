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
	"fmt"
	"iter"
	"log/slog"
	"strings"
	"sync"

	"github.com/dgraph-io/badger/v4"
)

// indexCacheSize bounds the memory for table indexes and bloom filters. Badger
// otherwise keeps all of them in memory, which grows with the database.
const indexCacheSize = 256 << 20

var schemaKey = []byte{metaPrefix, 0}

// Options configures Open. The zero value is ready for use.
type Options struct {
	// Logger receives Badger's messages. Nil discards them.
	Logger *slog.Logger
	// NoSync lets the operating system delay writes. A killed process still
	// loses nothing, but a power failure can lose the latest batches.
	NoSync bool

	memTableSize int64
}

// Badger is a DB stored in a directory or in memory.
type Badger struct {
	db *badger.DB

	// writer admits one Commit at a time.
	writer sync.Mutex
	// view is write-locked while a journaled batch is applied in parts, when no
	// new snapshot may be taken.
	view sync.RWMutex
	// incomplete is set when a journaled batch failed part way. The writer and
	// view locks guard it.
	incomplete bool

	// testHook runs after each step of a journaled batch.
	testHook func(step) error
}

var _ DB = (*Badger)(nil)

// Open opens the database in dir, creating it if there is none. One process can
// have it open at a time.
func Open(dir string, opts Options) (*Badger, error) {
	bo := badger.DefaultOptions(dir).WithSyncWrites(!opts.NoSync)
	if opts.memTableSize != 0 {
		bo = bo.WithMemTableSize(opts.memTableSize)
	}
	db, err := open(bo, opts.Logger)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", dir, err)
	}
	return db, nil
}

// OpenMemory returns an empty database that is lost when closed.
func OpenMemory() (*Badger, error) {
	db, err := open(badger.DefaultOptions("").WithInMemory(true), nil)
	if err != nil {
		return nil, fmt.Errorf("open in-memory database: %w", err)
	}
	return db, nil
}

func open(opts badger.Options, log *slog.Logger) (*Badger, error) {
	opts = opts.
		WithLogger(nil).
		WithIndexCacheSize(indexCacheSize).
		// Commits are serialized and never depend on reads in the same batch.
		WithDetectConflicts(false)
	if log != nil {
		opts = opts.WithLogger(logAdapter{log})
	}
	db, err := badger.Open(opts)
	if err != nil {
		return nil, err
	}
	b := &Badger{db: db}
	if err := b.prepare(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return b, nil
}

func (b *Badger) prepare() error {
	if err := b.checkSchema(); err != nil {
		return err
	}
	if err := b.recoverJournal(); err != nil {
		return fmt.Errorf("complete interrupted batch: %w", err)
	}
	return nil
}

// checkSchema accepts a database of the current schema and marks an empty one.
func (b *Badger) checkSchema() error {
	want := binary.BigEndian.AppendUint32(nil, SchemaVersion)
	return b.db.Update(func(txn *badger.Txn) error {
		item, err := txn.Get(schemaKey)
		if errors.Is(err, badger.ErrKeyNotFound) {
			it := txn.NewIterator(badger.IteratorOptions{})
			defer it.Close()
			if it.Rewind(); it.Valid() {
				return fmt.Errorf("%w: the database has no schema version", ErrSchema)
			}
			return txn.Set(schemaKey, want)
		}
		if err != nil {
			return err
		}
		return item.Value(func(got []byte) error {
			switch {
			case bytes.Equal(got, want):
				return nil
			case len(got) != len(want):
				return fmt.Errorf("%w: malformed version %x", ErrSchema, got)
			case bytes.Compare(got, want) > 0:
				return fmt.Errorf(
					"%w: version %d is newer than %d, the latest this program supports",
					ErrSchema, binary.BigEndian.Uint32(got), SchemaVersion,
				)
			default:
				return fmt.Errorf(
					"%w: version %d is older than %d and cannot be upgraded",
					ErrSchema, binary.BigEndian.Uint32(got), SchemaVersion,
				)
			}
		})
	})
}

// Close releases the database.
func (b *Badger) Close() error {
	return b.db.Close()
}

// Snapshot implements DB.
func (b *Badger) Snapshot() (Snapshot, error) {
	b.view.RLock()
	defer b.view.RUnlock()
	if b.incomplete {
		return nil, ErrIncomplete
	}
	if b.db.IsClosed() {
		return nil, badger.ErrDBClosed
	}
	return &badgerSnapshot{txn: b.db.NewTransaction(false)}, nil
}

type badgerSnapshot struct {
	txn *badger.Txn
}

func (s *badgerSnapshot) Close() { s.txn.Discard() }

func (s *badgerSnapshot) Get(key []byte) ([]byte, error) {
	if !validKey(key) {
		return nil, ErrInvalidKey
	}
	item, err := s.txn.Get(key)
	if errors.Is(err, badger.ErrKeyNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return item.ValueCopy(nil)
}

func (s *badgerSnapshot) Scan(r Range) iter.Seq2[Entry, error] {
	return func(yield func(Entry, error) bool) {
		if r.Reverse && r.Start != nil && len(r.Start) == 0 {
			// No key is at or below the empty key, but Badger would rewind.
			return
		}
		opts := badger.DefaultIteratorOptions
		opts.Reverse = r.Reverse
		if !r.Reverse {
			// In a reverse scan Badger would apply the prefix to the entry just
			// above the range too, and stop there.
			opts.Prefix = r.Prefix
		}
		it := s.txn.NewIterator(opts)
		defer it.Close()

		if r.Reverse {
			seekLast(it, r)
		} else {
			it.Seek(highest(r.Prefix, r.Start, []byte{metaPrefix + 1}))
		}
		var value []byte
		for ; it.Valid(); it.Next() {
			key := it.Item().Key()
			if !bytes.HasPrefix(key, r.Prefix) || key[0] == metaPrefix {
				return
			}
			var err error
			if value, err = it.Item().ValueCopy(value); err != nil {
				yield(Entry{}, err)
				return
			}
			if !yield(Entry{Key: key, Value: value}, nil) {
				return
			}
		}
	}
}

// seekLast moves a reverse iterator to the highest key of r.
func seekLast(it *badger.Iterator, r Range) {
	end := prefixEnd(r.Prefix)
	if r.Start != nil && (end == nil || bytes.Compare(r.Start, end) < 0) {
		it.Seek(r.Start)
		return
	}
	it.Seek(end)
	if end != nil && it.Valid() && bytes.Equal(it.Item().Key(), end) {
		it.Next()
	}
}

// prefixEnd returns the lowest key above every key with the prefix, or nil when
// there is none.
func prefixEnd(prefix []byte) []byte {
	for i := len(prefix) - 1; i >= 0; i-- {
		if prefix[i] != 0xff {
			end := bytes.Clone(prefix[:i+1])
			end[i]++
			return end
		}
	}
	return nil
}

func highest(keys ...[]byte) []byte {
	var top []byte
	for _, k := range keys {
		if bytes.Compare(k, top) > 0 {
			top = k
		}
	}
	return top
}

// maxKeySize is Badger's limit. A longer key must fail before a batch is
// journaled, because Badger would also reject it whenever the journal is
// applied again.
const maxKeySize = 65000

func validKey(key []byte) bool {
	return len(key) > 0 && len(key) <= maxKeySize && key[0] != metaPrefix && !bytes.HasPrefix(key, []byte("!badger!"))
}

// write is a Put, or a Delete.
type write struct {
	key    []byte
	value  []byte
	remove bool
}

func (w write) apply(txn *badger.Txn) error {
	if w.remove {
		return txn.Delete(w.key)
	}
	return txn.Set(w.key, w.value)
}

type batch struct {
	db     *Badger
	writes []write
	err    error
}

// NewBatch implements DB.
func (b *Badger) NewBatch() Batch {
	return &batch{db: b}
}

func (b *batch) Put(key, value []byte) { b.add(write{key: key, value: value}) }

func (b *batch) Delete(key []byte) { b.add(write{key: key, remove: true}) }

func (b *batch) add(w write) {
	switch {
	case b.err != nil:
	case !validKey(w.key):
		b.err = fmt.Errorf("%w: %.32x", ErrInvalidKey, w.key)
	case len(w.value) > MaxValueSize:
		// Badger would move it to its value log, whose sync and read errors it
		// logs but does not return. In memory it would reject it only when
		// applied, which is too late for a journaled batch.
		b.err = fmt.Errorf("%w: %d bytes at %.32x", ErrValueTooLarge, len(w.value), w.key)
	}
	b.writes = append(b.writes, w)
}

func (b *batch) Commit() error {
	if b.err != nil {
		return b.err
	}
	return b.db.commit(b.writes)
}

func (b *Badger) commit(writes []write) error {
	b.writer.Lock()
	defer b.writer.Unlock()
	if b.incomplete {
		return ErrIncomplete
	}
	err := b.db.Update(func(txn *badger.Txn) error {
		for _, w := range writes {
			if err := w.apply(txn); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, badger.ErrTxnTooBig) {
		return b.commitJournaled(writes)
	}
	return err
}

type logAdapter struct{ log *slog.Logger }

func (l logAdapter) message(format string, args []any) string {
	return strings.TrimSpace(fmt.Sprintf(format, args...))
}

func (l logAdapter) Errorf(format string, args ...any)   { l.log.Error(l.message(format, args)) }
func (l logAdapter) Warningf(format string, args ...any) { l.log.Warn(l.message(format, args)) }

// Badger reports routine compactions at its info level.
func (l logAdapter) Infof(format string, args ...any)  { l.log.Debug(l.message(format, args)) }
func (l logAdapter) Debugf(format string, args ...any) { l.log.Debug(l.message(format, args)) }
