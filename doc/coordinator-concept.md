# Coordinator Concept

In distributed mode, Concord runs as multiple instances which share one transactional key-value store. The coordinator is a thin layer on that store: it tells the other instances about changes which affect what they keep in memory. It is a library inside each instance, not a separate service.

<figure>
<img src="img/architecture.png" alt="architecture" />
</figure>

The coordinator does not run a consensus protocol. Agreement, replication, and durability come from the store, such as FoundationDB. This is the main difference from general coordination services such as ZooKeeper, etcd, and Consul.

## Scope

go-concord provides the coordination functions that [PuzzleDB](https://github.com/cybergarage/puzzledb-go) needs:

- Messages: a node posts a message, and the other running nodes receive it. PuzzleDB uses this to erase cached definitions after a schema change.

- Node states: a node stores its state, and other nodes can list the states of a cluster. The states are records only. A node does not update its state when it stops, so its last state remains.

The following functions are out of scope: leader election, distributed locks, leases, watches, failure detection, and configuration management.

## Guarantees

The coordinator is designed to provide the following guarantees when the store meets the requirements below:

- **Order**: all messages in the store have one total order, and an instance receives them in that order.

- **At least once**: a message which is committed to the store is delivered to every other running instance. It can be delivered more than once, so receivers must be idempotent.

- **Polling**: an instance reads new messages about every 1 to 1.5 seconds. There is no upper bound on the delay.

It does not guarantee the following:

- An instance which starts later does not receive older messages. It starts with an empty cache, so it does not need them.

- A message is posted after the change which it describes is committed, in a separate transaction. It is lost if the instance stops in between.

- A message says nothing about whether cached data is current when it is used.

**A message is therefore a hint to refresh a cache early. Correctness must not depend on it.** A transaction which depends on shared data must read that data, or its version, in the same transaction.

## Store Requirements

The coordinator store must provide:

- Transactions which write several keys atomically.

- Serializable transactions. The store runs them one at a time, or rejects a commit if another transaction has changed a key or a scanned range that the transaction has read. Snapshot isolation or last-writer-wins is not enough.

- Range scans in key order, in both directions.

- Read errors which are reported to the caller, and not as an empty or a shorter result.

- The same data for all instances. The memdb store only works within one process.

A commit can return an error although the store has applied it. The coordinator then posts the messages again, which is why messages can be duplicated.

## Known Limitations

- Messages are never removed from the store.

- Records of stopped nodes are not removed.

## References

- Coordinator Services

  - [The Chubby lock service for loosely-coupled distributed systems](https://research.google/pubs/pub41344/)

  - [Apache ZooKeeper](https://zookeeper.apache.org/)

  - [Consul by HashiCorp](https://www.consul.io/)

  - [etcd by CoreOS](https://etcd.io/)

- [Distributed Coordination. How distributed systems reach consensus | by Imesha Sudasingha | Medium](https://loneidealist.medium.com/distributed-coordination-5eb8eabb2ff)

- [Apache Zookeeper vs etcd3. A comparison between distributed… | by Imesha Sudasingha | Medium](https://loneidealist.medium.com/apache-curator-vs-etcd3-9c1362600b26)
