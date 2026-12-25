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
	"errors"
	"fmt"

	"github.com/dgraph-io/badger/v4"
)

// Badger limits the size of a transaction, and a valid block can change more of
// the state than fits. A larger batch is made atomic with a journal:
//
//  1. Encode the whole batch and write it as journal chunks. A chunk can end in
//     the middle of a write.
//  2. Write a marker holding the number of chunks. From here on the batch is
//     durable.
//  3. Apply the batch in as many transactions as it needs. No snapshot can be
//     taken meanwhile.
//  4. Remove the marker, then the chunks.
//
// Opening a database with a marker repeats steps 3 and 4. Without a marker the
// batch never happened, and only its chunks are removed.

type step int

const (
	stepPartJournaled step = iota
	stepJournaled
	stepMarked
	stepPartApplied
	stepApplied
	stepUnmarked
)

var (
	journalMarkerKey   = []byte{metaPrefix, 1}
	journalChunkPrefix = []byte{metaPrefix, 2}
)

// journalChunkSize is small enough for Badger to keep chunks out of its value
// log, whose space is not reclaimed.
const journalChunkSize = 512 << 10

func journalChunkKey(n uint32) []byte {
	return binary.BigEndian.AppendUint32(append([]byte(nil), journalChunkPrefix...), n)
}

func (b *Badger) reached(s step) error {
	if b.testHook == nil {
		return nil
	}
	return b.testHook(s)
}

func (b *Badger) commitJournaled(writes []write) error {
	chunks, err := b.writeJournal(writes)
	if err != nil {
		return fmt.Errorf("journal batch: %w", err)
	}

	b.view.Lock()
	defer b.view.Unlock()
	// Once the marker may be durable, only success clears this.
	b.incomplete = true
	marker := binary.BigEndian.AppendUint32(nil, chunks)
	if err := b.update([]write{{key: journalMarkerKey, value: marker}}, stepMarked); err != nil {
		return fmt.Errorf("mark journal: %w", err)
	}
	if err := b.reached(stepMarked); err != nil {
		return err
	}
	if err := b.update(writes, stepPartApplied); err != nil {
		return fmt.Errorf("apply journaled batch: %w", err)
	}
	if err := b.reached(stepApplied); err != nil {
		return err
	}
	if err := b.clearJournal(); err != nil {
		return err
	}
	b.incomplete = false
	return nil
}

func (b *Badger) writeJournal(writes []write) (uint32, error) {
	var chunks uint32
	var pending []byte
	flush := func(size int) error {
		err := b.update(
			[]write{{key: journalChunkKey(chunks), value: pending[:size]}},
			stepPartJournaled,
		)
		if err != nil {
			return err
		}
		chunks++
		// Badger has written the chunk, so its memory can be used again.
		pending = pending[:copy(pending, pending[size:])]
		return b.reached(stepPartJournaled)
	}
	for _, w := range writes {
		pending = appendWrite(pending, w)
		for len(pending) >= journalChunkSize {
			if err := flush(journalChunkSize); err != nil {
				return 0, err
			}
		}
	}
	if len(pending) > 0 {
		if err := flush(len(pending)); err != nil {
			return 0, err
		}
	}
	return chunks, b.reached(stepJournaled)
}

// update applies writes in order, starting a new transaction whenever one is
// full. It reports each full transaction as the given step.
func (b *Badger) update(writes []write, full step) error {
	txn := b.db.NewTransaction(true)
	defer func() { txn.Discard() }()
	for _, w := range writes {
		err := w.apply(txn)
		if errors.Is(err, badger.ErrTxnTooBig) {
			if err := txn.Commit(); err != nil {
				return err
			}
			txn = b.db.NewTransaction(true)
			if err := b.reached(full); err != nil {
				return err
			}
			err = w.apply(txn)
		}
		if err != nil {
			return err
		}
	}
	return txn.Commit()
}

func (b *Badger) clearJournal() error {
	if err := b.update([]write{{key: journalMarkerKey, remove: true}}, stepUnmarked); err != nil {
		return fmt.Errorf("remove journal marker: %w", err)
	}
	if err := b.reached(stepUnmarked); err != nil {
		return err
	}
	var removals []write
	err := b.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.IteratorOptions{Prefix: journalChunkPrefix})
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			removals = append(removals, write{key: it.Item().KeyCopy(nil), remove: true})
		}
		return nil
	})
	if err == nil {
		err = b.update(removals, stepUnmarked)
	}
	if err != nil {
		return fmt.Errorf("remove journal: %w", err)
	}
	return nil
}

func (b *Badger) recoverJournal() error {
	var journal []byte
	err := b.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get(journalMarkerKey)
		if errors.Is(err, badger.ErrKeyNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		marker, err := item.ValueCopy(nil)
		if err != nil {
			return err
		}
		if len(marker) != 4 {
			return errors.New("malformed journal marker")
		}
		for n := range binary.BigEndian.Uint32(marker) {
			item, err := txn.Get(journalChunkKey(n))
			if err != nil {
				return fmt.Errorf("journal chunk %d: %w", n, err)
			}
			err = item.Value(func(chunk []byte) error {
				journal = append(journal, chunk...)
				return nil
			})
			if err != nil {
				return fmt.Errorf("journal chunk %d: %w", n, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writes, err := decodeWrites(journal)
	if err != nil {
		return err
	}
	if err := b.update(writes, stepPartApplied); err != nil {
		return err
	}
	return b.clearJournal()
}

// A journaled write is remove(1) keyLength(4) valueLength(4) key value.
const writeHeaderSize = 9

func appendWrite(buf []byte, w write) []byte {
	var remove byte
	if w.remove {
		remove = 1
	}
	buf = append(buf, remove)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(w.key)))   //nolint:gosec // Badger rejects entries this large
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(w.value))) //nolint:gosec // Badger rejects entries this large
	buf = append(buf, w.key...)
	return append(buf, w.value...)
}

func decodeWrites(buf []byte) ([]write, error) {
	var writes []write
	for len(buf) > 0 {
		if len(buf) < writeHeaderSize {
			return nil, errors.New("truncated journal")
		}
		remove := buf[0] == 1
		key := uint64(binary.BigEndian.Uint32(buf[1:]))
		value := uint64(binary.BigEndian.Uint32(buf[5:]))
		buf = buf[writeHeaderSize:]
		if uint64(len(buf)) < key+value {
			return nil, errors.New("truncated journal")
		}
		writes = append(writes, write{key: buf[:key], value: buf[key : key+value], remove: remove})
		buf = buf[key+value:]
	}
	return writes, nil
}
