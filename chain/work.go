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

package chain

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/blinklabs-io/ergo-node/consensus"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/blinklabs-io/ergo-node/sigma"
)

// proofsOfWork checks the proofs of work of several headers at once, as they take most
// of the time of validating a header.
type proofsOfWork struct {
	// checks is nil for a header that is not checked here.
	checks  []*proofOfWork
	next    atomic.Int64
	workers sync.WaitGroup
}

type proofOfWork struct {
	done chan struct{}
	err  error
}

// startProofsOfWork starts to check the headers whose parents are valid or come before
// them in the list. The others are rejected without that work.
func (u *update) startProofsOfWork(p params.PoW, headers []*sigma.Header) (*proofsOfWork, error) {
	w := &proofsOfWork{checks: make([]*proofOfWork, len(headers))}
	connected := map[crypto.Digest]bool{}
	for i, h := range headers {
		if h.Height != consensus.GenesisHeight && !connected[h.ParentID] {
			parent, err := u.info(h.ParentID)
			if errors.Is(err, ErrNotFound) || parent != nil && parent.Invalid {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		connected[h.ID] = true
		w.checks[i] = &proofOfWork{done: make(chan struct{})}
	}
	for range min(runtime.GOMAXPROCS(0), len(headers)) {
		w.workers.Go(func() {
			for i := w.next.Add(1) - 1; i < int64(len(headers)); i = w.next.Add(1) - 1 {
				if check := w.checks[i]; check != nil {
					check.err = consensus.CheckProofOfWork(p, headers[i])
					close(check.done)
				}
			}
		})
	}
	return w, nil
}

// result returns a function that waits for the check of a header, or nil if there is
// none.
func (w *proofsOfWork) result(i int) func() error {
	check := w.checks[i]
	if check == nil {
		return nil
	}
	return func() error {
		<-check.done
		return check.err
	}
}

// stop abandons the checks that have not started.
func (w *proofsOfWork) stop() {
	w.next.Store(int64(len(w.checks)))
	w.workers.Wait()
}
