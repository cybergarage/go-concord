# Mailbox Model

[Mailbox.tla](Mailbox.tla) is a PlusCal/TLA+ model of the coordinator worker, which exchanges messages between nodes through a shared key-value store. It checks two algorithms under three transaction rules of the store.

| `Algorithm` | Message key | Read position | Own messages |
| --- | --- | --- | --- |
| `Current` (go-concord 5e9c105) | node clock + 1 | the same node clock | skipped by host name |
| `Fixed` | latest key in the mailbox + 1 | last key read in a committed transaction | skipped by node ID |

| `Backend` | Transaction rule |
| --- | --- |
| `BlindLWW` | Overlapping transactions always commit. The last write to a key wins. |
| `Serial` | One transaction at a time, such as go-memdb write transactions. |
| `ScanConflict` | A commit is rejected if another commit wrote into the scanned key range. This is the rule that the FoundationDB adapter of PuzzleDB relies on, not a model of all of FoundationDB. |

## Invariants

- `NoOverwrite`: every message whose commit was applied is still in the mailbox.
- `NoSkip`: no node has moved its read position past a message that it has not passed to its observers.

## Results

Checked with TLC 1.7.4. All nodes report the same host name in the `samehost` and `fixed` configurations. `fixed-serial` and `fixed-conflict` also include one commit that is applied but reported as failed.

| Configuration | Nodes x messages | Result |
| --- | --- | --- |
| `current-lww-overwrite` | 2 x 3 | `NoOverwrite` violated |
| `current-serial-overwrite` | 2 x 3 | no error |
| `current-conflict-overwrite` | 2 x 3 | no error |
| `current-serial-samehost-overwrite` | 2 x 3 | `NoOverwrite` violated |
| `current-conflict-samehost-overwrite` | 2 x 3 | `NoOverwrite` violated |
| `current-serial-skip` | 2 x 3 | `NoSkip` violated |
| `fixed-lww` | 2 x 3 | `NoOverwrite` violated |
| `fixed-serial` | 2 x 3 | no error |
| `fixed-conflict` | 2 x 3 | no error |
| `fixed-conflict-3nodes` | 3 x 2 | no error |

`fixed-lww` shows that the fix still needs a store with one of the other two rules.

### Skipped message (`current-serial-skip`)

1. `n1` posts two messages in one transaction, under the keys 2 and 3. Its clock is 3.
2. `n2` receives both. It advances its clock once per message, to 5.
3. `n1` posts a third message under the key 4.
4. `n2` stops its scan at the first key below 5, so it never reads the third message.

### Overwritten message (`current-serial-samehost-overwrite`)

1. `n1` posts a message under the key 2.
2. `n2` skips the message because the host name is its own, and does not advance its clock from 1.
3. `n2` posts its message under the key 2 and replaces the message of `n1`.

## What the model does not cover

The results hold within the bounds above. The model does not cover deleted messages, node restarts, clock overflow, read errors, or whether an unread message is eventually read. It also does not prove that the Go code matches the model.

## Running

Download `tla2tools.jar` from the [TLA+ releases](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4), and run:

```
TLA2TOOLS=/path/to/tla2tools.jar ./check.sh
```

The script fails if a configuration does not give the expected result, including the expected violations. After editing the PlusCal algorithm, translate it again with `java -cp tla2tools.jar pcal.trans -nocfg Mailbox.tla`.
