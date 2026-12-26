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

// Package storage is the node's key-value store. The DB interface is what other
// packages use; Badger implements it. Key formats are in keys.go.
package storage

import (
	"errors"
	"iter"
)

var (
	// ErrNotFound reports that a key is absent.
	ErrNotFound = errors.New("key not found")
	// ErrInvalidKey reports a key that is empty, longer than 65,000 bytes or
	// reserved by this package.
	ErrInvalidKey = errors.New("invalid key")
	// ErrValueTooLarge reports a value longer than MaxValueSize.
	ErrValueTooLarge = errors.New("value too large")
	// ErrSchema reports a database that this version cannot read.
	ErrSchema = errors.New("unsupported database schema")
	// ErrIncomplete reports that an earlier batch failed after it became
	// durable. Opening the database again completes that batch.
	ErrIncomplete = errors.New("an earlier batch is incomplete, reopen the database")
)

// MaxValueSize is the longest value a batch accepts. PutSection stores longer
// data.
const MaxValueSize = 1<<20 - 1

// DB is an ordered key-value store. Its methods are safe for concurrent use.
type DB interface {
	// Snapshot returns a view that later commits do not change. The caller
	// closes it. Old values cannot be reclaimed while it is open.
	Snapshot() (Snapshot, error)
	NewBatch() Batch
	// Close requires every snapshot to be closed.
	Close() error
}

// Snapshot is a consistent read-only view.
type Snapshot interface {
	// Get returns a copy of the value, or ErrNotFound.
	Get(key []byte) ([]byte, error)
	// Scan yields entries in key order. An error ends the scan.
	Scan(r Range) iter.Seq2[Entry, error]
	Close()
}

// Batch collects writes that take effect together. Later writes to a key
// override earlier ones. A batch can hold any number of writes. It is not safe
// for concurrent use.
type Batch interface {
	// Put and Delete keep the slices, which must not change until Commit
	// returns. An invalid key or a value over MaxValueSize makes Commit fail.
	Put(key, value []byte)
	Delete(key []byte)
	// Commit applies every write or none, even if the process dies during it.
	// The batch must not be used afterwards.
	Commit() error
}

// Range selects the keys of a scan.
type Range struct {
	Prefix []byte
	// Start, when not nil, is the first key to consider: the lowest one, or the
	// highest one in a reverse scan. It need not exist.
	Start   []byte
	Reverse bool
}

// Entry is a key and its value. The slices are valid until the scan advances.
type Entry struct {
	Key   []byte
	Value []byte
}
