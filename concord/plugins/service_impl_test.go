// Copyright (C) 2022 The Concord Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package plugins_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/cybergarage/go-concord/concord"
	"github.com/cybergarage/go-concord/concord/coordinator"
	"github.com/cybergarage/go-concord/concord/document"
	"github.com/cybergarage/go-concord/concord/plugins"
	"github.com/cybergarage/go-concord/concord/plugins/memdb"
	"github.com/cybergarage/go-concord/concord/store"
)

const cycleWait = 4 * time.Second // more than two worker cycles (1.0-1.5s each)

var errCommit = errors.New("commit failed")

// commitErrorStore is a store whose commits can be made to fail.
type commitErrorStore struct {
	store.Store
	sync.Mutex
	failures int
	applied  bool // whether the failed commits are applied nevertheless
	failed   int
}

func (s *commitErrorStore) failNext(n int, applied bool) {
	s.Lock()
	defer s.Unlock()
	s.failures, s.applied, s.failed = n, applied, 0
}

func (s *commitErrorStore) failedCount() int {
	s.Lock()
	defer s.Unlock()
	return s.failed
}

func (s *commitErrorStore) Transact() (store.Transaction, error) {
	txn, err := s.Store.Transact()
	if err != nil {
		return nil, err
	}
	return &commitErrorTransaction{Transaction: txn, store: s}, nil
}

type commitErrorTransaction struct {
	store.Transaction
	store *commitErrorStore
}

func (txn *commitErrorTransaction) Commit() error {
	txn.store.Lock()
	defer txn.store.Unlock()
	if txn.store.failures == 0 {
		return txn.Transaction.Commit()
	}
	txn.store.failures--
	txn.store.failed++
	if txn.store.applied {
		return errors.Join(errCommit, txn.Transaction.Commit())
	}
	return errors.Join(errCommit, txn.Cancel())
}

type recorder struct {
	sync.Mutex
	values []int
	onMsg  func()
}

func (r *recorder) OnMessageReceived(msg coordinator.Message) {
	if r.onMsg != nil {
		r.onMsg()
	}
	r.Lock()
	defer r.Unlock()
	var v int
	if err := msg.UnmarshalTo(&v); err != nil {
		v = -1
	}
	r.values = append(r.values, v)
}

func (r *recorder) received() []int {
	r.Lock()
	defer r.Unlock()
	return slices.Clone(r.values)
}

func newTestService(t *testing.T, r *recorder) (concord.Service, *commitErrorStore) {
	t.Helper()
	base, err := memdb.NewStore(memdb.WithStoreKeyCoder(plugins.NewDefaultKeyCoder()))
	if err != nil {
		t.Fatal(err)
	}
	s := &commitErrorStore{Store: base}
	service, err := plugins.NewService(plugins.WithServiceStore(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.AddObserver(r); err != nil {
		t.Fatal(err)
	}
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Stop() })
	return service, s
}

func postValues(t *testing.T, service concord.Service, values ...int) {
	t.Helper()
	for _, v := range values {
		msg, err := coordinator.NewMessageWith(coordinator.UserMessage, coordinator.CreatedEvent, v)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.PostMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCommitErrorRetry checks that a failed commit neither loses the received
// messages nor the posted messages.
func TestCommitErrorRetry(t *testing.T) {
	tests := []struct {
		name    string
		applied bool
	}{
		{"rejected", false},
		{"applied", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotA, gotB := &recorder{}, &recorder{}
			a, storeA := newTestService(t, gotA)
			b, storeB := newTestService(t, gotB)
			storeA.failNext(1, test.applied)
			storeB.failNext(1, test.applied)
			postValues(t, a, 1, 2)
			postValues(t, b, 3)
			time.Sleep(2 * cycleWait)

			if storeA.failedCount() != 1 || storeB.failedCount() != 1 {
				t.Fatalf("failed commits = %d, %d, want 1, 1", storeA.failedCount(), storeB.failedCount())
			}
			// A commit which is applied but reported as failed is posted again,
			// so duplicates are only allowed in that case.
			wantA, wantB := []int{3}, []int{1, 2}
			if test.applied {
				wantA, wantB = []int{3, 3}, []int{1, 2, 1, 2}
			}
			if v := gotA.received(); !slices.Equal(v, wantA) {
				t.Errorf("a received %v, want %v", v, wantA)
			}
			if v := gotB.received(); !slices.Equal(v, wantB) {
				t.Errorf("b received %v, want %v", v, wantB)
			}
		})
	}
}

// TestObserverCanPostMessage checks that an observer can call the coordinator.
func TestObserverCanPostMessage(t *testing.T) {
	gotA, gotB := &recorder{}, &recorder{}
	a, _ := newTestService(t, gotA)
	b, _ := newTestService(t, gotB)
	gotB.onMsg = func() { postValues(t, b, 2) }
	postValues(t, a, 1)
	time.Sleep(2 * cycleWait)
	if v := gotA.received(); !slices.Equal(v, []int{2}) {
		t.Errorf("a received %v, want [2]", v)
	}
}

// TestStateObjects checks that the state objects are readable after the transaction is closed.
func TestStateObjects(t *testing.T) {
	const testState = coordinator.StateType('T')

	service, _ := newTestService(t, &recorder{})
	for _, name := range []string{"a", "b"} {
		obj, err := document.NewObjectFrom(document.NewKeyWith(name), name)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.SetStateObject(testState, obj); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := service.StateObjects(testState)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for rs.Next() {
		obj, err := rs.Object()
		if err != nil {
			t.Fatal(err)
		}
		var name string
		if err := obj.Unmarshal(&name); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("StateObjects() = %v, want [a b]", got)
	}
}
