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

package concordtest

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/cybergarage/go-concord/concord/coordinator"
	"github.com/cybergarage/go-concord/concord/plugins/memdb"
)

const mailboxWait = 4 * time.Second // more than two worker cycles (1.0-1.5s each)

type valueObserver struct {
	sync.Mutex
	values []int
}

func (o *valueObserver) OnMessageReceived(msg coordinator.Message) {
	o.Lock()
	defer o.Unlock()
	var m testMessage
	if err := msg.UnmarshalTo(&m); err == nil {
		o.values = append(o.values, m.Value)
	}
}

func (o *valueObserver) received() []int {
	o.Lock()
	defer o.Unlock()
	return slices.Clone(o.values)
}

func newMailboxService(t *testing.T, host string) (*Service, *valueObserver) {
	t.Helper()
	s, err := memdb.NewService()
	if err != nil {
		t.Fatal(err)
	}
	s.SetHost(host)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	o := &valueObserver{}
	if err := s.AddObserver(o); err != nil {
		t.Fatal(err)
	}
	return NewServiceWith(s), o
}

func postValues(t *testing.T, s *Service, values ...int) {
	t.Helper()
	for _, v := range values {
		msg, err := coordinator.NewMessageWith(coordinator.UserMessage, coordinator.CreatedEvent, &testMessage{Value: v})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.PostMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(mailboxWait)
}

func countMailbox(t *testing.T, s *Service) int {
	t.Helper()
	txn, err := s.Transact()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = txn.Cancel() }()
	rs, err := txn.Scan(coordinator.NewMessageScanKey())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rs.Next() {
		n++
	}
	return n
}

// TestMailboxDeliveryAfterBatch checks that a message posted after a batch is
// still delivered to a node that has received the batch.
func TestMailboxDeliveryAfterBatch(t *testing.T) {
	_, got := newMailboxService(t, "host1")
	sender, _ := newMailboxService(t, "host2")
	postValues(t, sender, 1, 2, 3)
	postValues(t, sender, 4)
	if v := got.received(); !slices.Equal(v, []int{1, 2, 3, 4}) {
		t.Errorf("received %v, want [1 2 3 4]", v)
	}
}

// TestMailboxNoOverwriteOnSameHost checks that two nodes which report the same
// host name neither overwrite nor ignore each other's messages.
func TestMailboxNoOverwriteOnSameHost(t *testing.T) {
	a, gotA := newMailboxService(t, "host1")
	b, gotB := newMailboxService(t, "host1")
	before := countMailbox(t, a)
	postValues(t, a, 1)
	postValues(t, b, 2)
	if n := countMailbox(t, a) - before; n != 2 {
		t.Errorf("mailbox has %d new records, want 2", n)
	}
	if v := gotA.received(); !slices.Equal(v, []int{2}) {
		t.Errorf("first node received %v, want [2]", v)
	}
	if v := gotB.received(); !slices.Equal(v, []int{1}) {
		t.Errorf("second node received %v, want [1]", v)
	}
}
