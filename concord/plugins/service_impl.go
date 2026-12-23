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

package plugins

import (
	"context"
	"errors"
	"math/rand"
	"slices"
	"time"

	"github.com/cybergarage/go-cbor/cbor"
	"github.com/cybergarage/go-concord/concord"
	"github.com/cybergarage/go-concord/concord/cluster"
	"github.com/cybergarage/go-concord/concord/coordinator"
	"github.com/cybergarage/go-concord/concord/document"
	"github.com/cybergarage/go-concord/concord/store"
	"github.com/cybergarage/go-logger/log"
	"github.com/cybergarage/go-serix/serix/plugins/document/key/composite"
)

const (
	DefaultStoreScanInterval = time.Second
)

// KeyCoder represents a key coder for document keys.
type KeyCoder = store.KeyCoder

// Store represents a coordinator store.
type Store = coordinator.Store

type serviceImpl struct {
	name string
	Store
	cluster.Node
	*time.Ticker
	observers []coordinator.Observer
	*coordinator.MessageQueue
	// position is the clock of the last mailbox record that this node has
	// processed in a committed transaction. Records above it are unread.
	position  cluster.Clock
	ctx       context.Context
	ctxCancel context.CancelFunc
}

// NewDefaultKeyCoder returns a new default key coder for the coordinator service.
func NewDefaultKeyCoder() store.KeyCoder {
	return composite.NewCoder()
}

// ServiceOptions represents options for the coordinator service.
type ServiceOptions func(service *serviceImpl)

// WithServiceName returns a service option with the specified service name.
func WithServiceName(name string) ServiceOptions {
	return func(service *serviceImpl) {
		service.name = name
	}
}

// WithServiceStore returns a service option with the specified store.
func WithServiceStore(store store.Store) ServiceOptions {
	return func(service *serviceImpl) {
		service.Store = coordinator.NewStoreWith(store)
	}
}

// WithServiceNode returns a service option with the specified cluster node.
func WithServiceNode(node cluster.Node) ServiceOptions {
	return func(service *serviceImpl) {
		service.Node = node
	}
}

// NewService returns a new coordinator service instance.
func NewService(opts ...ServiceOptions) (Service, error) {
	ctx, cancel := context.WithCancel(context.Background())
	coord := &serviceImpl{
		name:         "",
		Store:        nil,
		Node:         cluster.NewNode(),
		Ticker:       time.NewTicker(time.Second),
		observers:    make([]concord.Observer, 0),
		MessageQueue: coordinator.NewMessageQueue(),
		position:     cluster.NewClock(),
		ctx:          ctx,
		ctxCancel:    cancel,
	}
	for _, opt := range opts {
		opt(coord)
	}
	if coord.Store == nil {
		return nil, errors.New("store is not set")
	}
	return coord, nil
}

// ServiceName returns the name of the coordinator service.
func (coord *serviceImpl) ServiceName() string {
	return coord.name
}

// AddObserver adds the specified observer.
func (coord *serviceImpl) AddObserver(newObserver coordinator.Observer) error {
	coord.Lock()
	defer coord.Unlock()

	if slices.Contains(coord.observers, newObserver) {
		return nil
	}
	coord.observers = append(coord.observers, newObserver)
	return nil
}

// SetStateObject sets the state object for the specified key.
func (coord *serviceImpl) SetStateObject(t coordinator.StateType, obj coordinator.Object) error {
	txn, err := coord.Transact()
	if err != nil {
		return err
	}
	steteKey := coordinator.NewStateKeyWith(t, obj.Key()...)
	err = txn.Set(document.NewObjectWith(steteKey, obj.Bytes()))
	if err != nil {
		return errors.Join(err, txn.Cancel())
	}
	return txn.Commit()
}

// StateObject gets the object for the specified key and state type.
func (coord *serviceImpl) StateObject(t coordinator.StateType, key coordinator.Key) (coordinator.Object, error) {
	txn, err := coord.Transact()
	if err != nil {
		return nil, err
	}
	steteKey := coordinator.NewStateKeyWith(t, key...)
	obj, err := txn.Get(steteKey)
	if err != nil {
		return nil, errors.Join(err, txn.Cancel())
	}
	err = txn.Commit()
	return obj, err
}

// StateObjects gets the result set for the specified key and state type.
func (coord *serviceImpl) StateObjects(t coordinator.StateType) (coordinator.ResultSet, error) {
	txn, err := coord.Transact()
	if err != nil {
		return nil, err
	}
	rs, err := txn.Scan(coordinator.NewScanStateKeyWith(t))
	if err != nil {
		return nil, errors.Join(err, txn.Cancel())
	}
	defer rs.Close()

	// Read the objects before the commit. A store can refuse to read after it.

	objs := []coordinator.Object{}
	for rs.Next() {
		obj, err := rs.Object()
		if err != nil {
			return nil, errors.Join(err, txn.Cancel())
		}
		objs = append(objs, obj)
	}
	if err := rs.Err(); err != nil {
		return nil, errors.Join(err, txn.Cancel())
	}
	if err := txn.Commit(); err != nil {
		return nil, err
	}

	return newObjectResultSet(objs), nil
}

// notifyMessages passes the messages to the observers in clock order. It must be
// called without the lock so that observers can call the coordinator.
func (coord *serviceImpl) notifyMessages(msgs []coordinator.Message) {
	coord.Lock()
	observers := slices.Clone(coord.observers)
	coord.Unlock()

	for _, msg := range msgs {
		log.Infof("RECV message: %s %s (%d)", msg.From().Host(), msg.Event().String(), msg.Clock())
		for _, observer := range observers {
			observer.OnMessageReceived(msg)
		}
	}
}

func (coord *serviceImpl) getLatestMessages(txn coordinator.Transaction) (coordinator.ResultSet, error) {
	key := coordinator.NewMessageScanKey()
	rs, err := txn.Scan(
		key,
		store.OrderDesc)
	return rs, err
}

// receiveMessages reads the mailbox records above the read position. It returns
// the messages of the other nodes in clock order and the latest clock in the
// mailbox. The scan is a part of the transaction, so a store which allows
// overlapping transactions must reject the commit if the scanned range changed.
func (coord *serviceImpl) receiveMessages(txn coordinator.Transaction) ([]coordinator.Message, cluster.Clock, error) {
	latestClock := coord.position

	rs, err := coord.getLatestMessages(txn)
	if err != nil {
		return nil, latestClock, err
	}
	defer rs.Close()

	msgs := []coordinator.Message{}
	for rs.Next() {
		msgObj := coordinator.NewMessageObject()
		obj, err := rs.Object()
		if err != nil {
			return nil, latestClock, err
		}
		err = obj.Unmarshal(msgObj)
		if err != nil {
			return nil, latestClock, err
		}

		// Stop at the first message which has already been processed
		if cluster.CompareClocks(msgObj.MsgClock, coord.position) <= 0 {
			break
		}

		latestClock = cluster.MaxClock(latestClock, msgObj.MsgClock)

		// Skip the self messages. Several nodes can share a host name.
		if msgObj.FromID == coord.ID() {
			continue
		}

		msgs = append(msgs, coordinator.NewMessageFrom(msgObj))
	}
	if err := rs.Err(); err != nil {
		return nil, latestClock, err
	}

	slices.Reverse(msgs)

	return msgs, latestClock, nil
}

func (coord *serviceImpl) getLatestMessageClock(txn coordinator.Transaction) (cluster.Clock, error) {
	rs, err := coord.getLatestMessages(txn)
	if err != nil {
		return 0, err
	}
	defer rs.Close()

	if !rs.Next() {
		return 0, rs.Err()
	}

	msgObj := coordinator.NewMessageObject()
	obj, err := rs.Object()
	if err != nil {
		return 0, err
	}
	err = obj.Unmarshal(msgObj)
	if err != nil {
		return 0, err
	}

	return msgObj.MsgClock, nil
}

// PostMessage posts the specified message to the coordinator.
func (coord *serviceImpl) PostMessage(msg coordinator.Message) error {
	coord.Lock()
	defer coord.Unlock()

	coord.EnqueueMessage(msg)

	return nil
}

// postMessage posts the specified message to the coordinator.
func (coord *serviceImpl) postMessage(txn coordinator.Transaction, msg coordinator.Message, clock cluster.Clock) error {
	obj, err := coordinator.NewMessageObjectWith(msg, coord, clock)
	if err != nil {
		return err
	}

	objBytes, err := cbor.Marshal(obj)
	if err != nil {
		return err
	}

	log.Infof("SEND message: %s %s (%d)", obj.FromHost, msg.Event().String(), obj.MsgClock)

	key := coordinator.NewMessageKeyWith(msg, clock)
	err = txn.Set(document.NewObjectWith(key, objBytes))
	if err != nil {
		return err
	}

	return nil
}

func (coord *serviceImpl) postNodeState(txn coordinator.Transaction, node cluster.Node, clock cluster.Clock) error {
	key := coordinator.NewNodeKeyWith(node)
	obj := coordinator.NewNodeObjectWith(node)
	obj.Clock = clock
	objBytes, err := cbor.Marshal(obj)
	if err != nil {
		return err
	}

	err = txn.Set(document.NewObjectWith(key, objBytes))
	if err != nil {
		return err
	}

	return nil
}

// SetNodeState posts the specified node state to the coordinator.
func (coord *serviceImpl) SetNodeState(node cluster.Node) error {
	coord.Lock()
	defer coord.Unlock()

	txn, err := coord.Transact()
	if err != nil {
		return err
	}

	err = coord.postNodeState(txn, node, node.Clock())
	if err != nil {
		return errors.Join(err, txn.Cancel())
	}

	err = txn.Commit()
	if err != nil {
		return err
	}

	return nil
}

// ClusterState gets the current cluster state.
func (coord *serviceImpl) ClusterState(name string) (cluster.Cluster, error) {
	coord.Lock()
	defer coord.Unlock()

	txn, err := coord.Transact()
	if err != nil {
		return nil, err
	}

	rs, err := txn.Scan(coordinator.NewClusterScanKeyWith(name))
	if err != nil {
		return nil, errors.Join(err, txn.Cancel())
	}
	defer rs.Close()

	nodes := []cluster.Node{}
	for rs.Next() {
		nodeObj := coordinator.NewNodeObject()
		obj, err := rs.Object()
		if err != nil {
			return nil, errors.Join(err, txn.Cancel())
		}
		err = obj.Unmarshal(nodeObj)
		if err != nil {
			return nil, errors.Join(err, txn.Cancel())
		}

		node, err := coordinator.NewNodeWith(nodeObj)
		if err != nil {
			return nil, errors.Join(err, txn.Cancel())
		}
		nodes = append(nodes, node)
	}
	if err := rs.Err(); err != nil {
		return nil, errors.Join(err, txn.Cancel())
	}

	err = txn.Commit()
	if err != nil {
		return nil, err
	}

	return cluster.NewClusterWith(name, nodes), nil
}

// Start starts this etcd coordinator.
func (coord *serviceImpl) Start() error {
	if err := coord.Store.Start(); err != nil {
		return err
	}

	txn, err := coord.Transact()
	if err != nil {
		return err
	}

	// Set latest message clock to the local clock

	clock, err := coord.getLatestMessageClock(txn)
	if err != nil {
		return errors.Join(err, txn.Cancel())
	}

	err = txn.Commit()
	if err != nil {
		return err
	}

	coord.Lock()
	coord.position = clock
	coord.SetClock(clock)
	coord.Unlock()

	// Start coordinator worker

	go func() {
		for {
			jitter := time.Duration(rand.Intn(int(DefaultStoreScanInterval/time.Millisecond/2))) * time.Millisecond //nolint:gosec
			select {
			case <-time.After(DefaultStoreScanInterval + jitter):
				msgs, err := coord.exchangeMessages()
				if err != nil {
					log.Warnf("coordinator worker: %s", err)
					continue
				}
				coord.notifyMessages(msgs)
			case <-coord.ctx.Done():
				return
			}
		}
	}()

	return nil
}

// exchangeMessages receives the unread messages and posts the queued messages in
// one transaction. The read position only moves when the commit succeeds. When
// it fails, the unread messages are read again and the queued messages are
// posted again in the next cycle, so the delivery is at least once if the store
// reports an error for a transaction that it has applied.
func (coord *serviceImpl) exchangeMessages() ([]coordinator.Message, error) {
	coord.Lock()
	defer coord.Unlock()

	txn, err := coord.Transact()
	if err != nil {
		return nil, err
	}

	receivedMsgs, clock, err := coord.receiveMessages(txn)
	if err != nil {
		return nil, errors.Join(err, txn.Cancel())
	}

	// Post the queued messages after the latest message in the mailbox

	postedMsgs := []coordinator.Message{}
	requeue := func() {
		for _, msg := range slices.Backward(postedMsgs) {
			coord.PushMessage(msg)
		}
	}

	for {
		msg, err := coord.PopMessage()
		if errors.Is(err, coordinator.ErrNoMessage) {
			break
		}
		if err != nil {
			requeue()
			return nil, errors.Join(err, txn.Cancel())
		}
		postedMsgs = append(postedMsgs, msg)
		clock += cluster.ClockDiffrent
		if err := coord.postMessage(txn, msg, clock); err != nil {
			requeue()
			return nil, errors.Join(err, txn.Cancel())
		}
	}

	// Update node status

	if clock != coord.position {
		if err := coord.postNodeState(txn, coord, clock); err != nil {
			requeue()
			return nil, errors.Join(err, txn.Cancel())
		}
	}

	if err := txn.Commit(); err != nil {
		requeue()
		return nil, err
	}

	if clock != coord.position {
		coord.position = clock
		coord.SetClock(clock)
	}

	return receivedMsgs, nil
}

// Stop stops this etcd coordinator.
func (coord *serviceImpl) Stop() error {
	coord.ctxCancel()
	<-coord.ctx.Done()

	if err := coord.Store.Stop(); err != nil {
		return err
	}

	return nil
}
