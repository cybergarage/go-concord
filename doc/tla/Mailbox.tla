------------------------------ MODULE Mailbox ------------------------------
(***************************************************************************)
(* The mailbox protocol of the go-concord coordinator worker               *)
(* (concord/plugins/service_impl.go).                                      *)
(*                                                                         *)
(* Every node runs one worker. In each cycle the worker opens a            *)
(* transaction, scans the shared mailbox for new messages, stages the      *)
(* messages of its local queue under numeric keys, and commits.            *)
(*                                                                         *)
(* Algorithm = "Current" is the worker at go-concord 5e9c105.              *)
(* Algorithm = "Fixed"   separates the read position from the send number. *)
(*                                                                         *)
(* Backend selects the transaction rule of the store:                      *)
(*   "BlindLWW"     overlapping transactions always commit, last write wins*)
(*   "Serial"       one transaction at a time, from Begin to Commit        *)
(*   "ScanConflict" a commit is rejected if another commit wrote into the  *)
(*                  key range that the scan has read                       *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets, TLC

CONSTANTS
    Nodes,       \* the set of nodes
    MaxMsgs,     \* the number of messages that each node posts
    Algorithm,   \* "Current" or "Fixed"
    Backend,     \* "BlindLWW", "Serial" or "ScanConflict"
    SameHost,    \* TRUE if all nodes report the same host name
    MaxUnknown,  \* how many commits may apply but be reported as failed
    NoNode       \* a model value

ASSUME /\ Algorithm \in {"Current", "Fixed"}
       /\ Backend \in {"BlindLWW", "Serial", "ScanConflict"}
       /\ SameHost \in BOOLEAN
       /\ MaxMsgs \in Nat /\ MaxUnknown \in Nat

Max(S) == CHOOSE x \in S : \A y \in S : y <= x
MaxOr0(S) == IF S = {} THEN 0 ELSE Max(S)

\* A message identity is <<sender, n>>: the n-th message posted by sender.
Sender(id) == id[1]

(*--algorithm Mailbox
variables
    mailbox = <<>>,                          \* key -> message identity
    committed = {},                          \* identities that were ever committed
    observed = [n \in Nodes |-> {}],         \* identities passed to the observers
    posted = [n \in Nodes |-> 0],
    queue = [n \in Nodes |-> <<>>],
    \* Current: the node clock. Fixed: the last mailbox key that was read.
    position = [n \in Nodes |-> IF Algorithm = "Current" THEN 1 ELSE 0],
    writer = NoNode,                         \* the lock of the Serial backend
    dirty = [n \in Nodes |-> {}],            \* keys committed by others since Begin
    unknowns = 0;

define
    \* Current skips its own messages by host name, Fixed by node ID.
    IsOwn(n, id) == IF Algorithm = "Current" /\ SameHost
                    THEN TRUE ELSE Sender(id) = n
end define;

process Worker \in Nodes
variables
    snapshot = <<>>,    \* the mailbox as of Begin
    low = 0,            \* the lowest key that the scan has read
    received = {},      \* keys of the received messages
    base = 0,           \* staged messages use the keys base+1, base+2, ...
    staged = <<>>;
begin
Idle:
    while TRUE do
        either
            \* The application posts a message.
            await posted[self] < MaxMsgs;
            posted[self] := posted[self] + 1;
            queue[self] := Append(queue[self], <<self, posted[self]>>);
        or
Begin:      if Backend = "Serial" then
                await writer = NoNode;
                writer := self;
            end if;
            snapshot := mailbox;
            dirty[self] := {};

Scan:       with keys = DOMAIN snapshot,
                 \* Current reads down to the first key < clock,
                 \* Fixed down to the first key <= read position.
                 new = IF Algorithm = "Current"
                       THEN {k \in keys : k >= position[self]}
                       ELSE {k \in keys : k > position[self]},
                 foreign = {k \in new : ~IsOwn(self, snapshot[k])}
            do
                low := MaxOr0(keys \ new);
                received := foreign;
                if Algorithm = "Current" then
                    \* SetReceivedClock is called once per message in
                    \* descending order, so the clock ends at max + count.
                    if foreign /= {} then
                        position[self] := Max(foreign) + Cardinality(foreign);
                    end if;
                    observed[self] := observed[self]
                                      \union {snapshot[k] : k \in foreign};
                end if;
            end with;

Stage:      staged := queue[self];
            queue[self] := <<>>;
            if Algorithm = "Current" then
                base := position[self];
                position[self] := position[self] + Len(staged);
            else
                base := MaxOr0(DOMAIN snapshot \union {position[self]});
            end if;

Commit:     with keys = (base + 1)..(base + Len(staged)),
                 writes = [k \in keys |-> staged[k - base]],
                 conflict = /\ Backend = "ScanConflict"
                            /\ \E k \in dirty[self] : k >= low,
                 unknown \in IF unknowns < MaxUnknown /\ staged /= <<>>
                             THEN BOOLEAN ELSE {FALSE}
            do
                if ~conflict then
                    mailbox := writes @@ mailbox;
                    committed := committed \union {staged[i] : i \in 1..Len(staged)};
                    dirty := [n \in Nodes |->
                                IF n = self THEN dirty[n] ELSE dirty[n] \union keys];
                end if;
                if conflict \/ unknown then
                    \* Commit returned an error: put the messages back.
                    queue[self] := staged \o queue[self];
                elsif Algorithm = "Fixed" then
                    position[self] := base + Len(staged);
                    observed[self] := observed[self]
                                      \union {snapshot[k] : k \in received};
                end if;
                if ~conflict /\ unknown then
                    unknowns := unknowns + 1;
                end if;
            end with;
            if writer = self then
                writer := NoNode;
            end if;
            snapshot := <<>>; low := 0; received := {}; base := 0; staged := <<>>;
        end either;
    end while;
end process;
end algorithm; *)
\* BEGIN TRANSLATION
VARIABLES mailbox, committed, observed, posted, queue, position, writer, 
          dirty, unknowns, pc

(* define statement *)
IsOwn(n, id) == IF Algorithm = "Current" /\ SameHost
                THEN TRUE ELSE Sender(id) = n

VARIABLES snapshot, low, received, base, staged

vars == << mailbox, committed, observed, posted, queue, position, writer, 
           dirty, unknowns, pc, snapshot, low, received, base, staged >>

ProcSet == (Nodes)

Init == (* Global variables *)
        /\ mailbox = <<>>
        /\ committed = {}
        /\ observed = [n \in Nodes |-> {}]
        /\ posted = [n \in Nodes |-> 0]
        /\ queue = [n \in Nodes |-> <<>>]
        /\ position = [n \in Nodes |-> IF Algorithm = "Current" THEN 1 ELSE 0]
        /\ writer = NoNode
        /\ dirty = [n \in Nodes |-> {}]
        /\ unknowns = 0
        (* Process Worker *)
        /\ snapshot = [self \in Nodes |-> <<>>]
        /\ low = [self \in Nodes |-> 0]
        /\ received = [self \in Nodes |-> {}]
        /\ base = [self \in Nodes |-> 0]
        /\ staged = [self \in Nodes |-> <<>>]
        /\ pc = [self \in ProcSet |-> "Idle"]

Idle(self) == /\ pc[self] = "Idle"
              /\ \/ /\ posted[self] < MaxMsgs
                    /\ posted' = [posted EXCEPT ![self] = posted[self] + 1]
                    /\ queue' = [queue EXCEPT ![self] = Append(queue[self], <<self, posted'[self]>>)]
                    /\ pc' = [pc EXCEPT ![self] = "Idle"]
                 \/ /\ pc' = [pc EXCEPT ![self] = "Begin"]
                    /\ UNCHANGED <<posted, queue>>
              /\ UNCHANGED << mailbox, committed, observed, position, writer, 
                              dirty, unknowns, snapshot, low, received, base, 
                              staged >>

Begin(self) == /\ pc[self] = "Begin"
               /\ IF Backend = "Serial"
                     THEN /\ writer = NoNode
                          /\ writer' = self
                     ELSE /\ TRUE
                          /\ UNCHANGED writer
               /\ snapshot' = [snapshot EXCEPT ![self] = mailbox]
               /\ dirty' = [dirty EXCEPT ![self] = {}]
               /\ pc' = [pc EXCEPT ![self] = "Scan"]
               /\ UNCHANGED << mailbox, committed, observed, posted, queue, 
                               position, unknowns, low, received, base, staged >>

Scan(self) == /\ pc[self] = "Scan"
              /\ LET keys == DOMAIN snapshot[self] IN
                   LET new == IF Algorithm = "Current"
                              THEN {k \in keys : k >= position[self]}
                              ELSE {k \in keys : k > position[self]} IN
                     LET foreign == {k \in new : ~IsOwn(self, snapshot[self][k])} IN
                       /\ low' = [low EXCEPT ![self] = MaxOr0(keys \ new)]
                       /\ received' = [received EXCEPT ![self] = foreign]
                       /\ IF Algorithm = "Current"
                             THEN /\ IF foreign /= {}
                                        THEN /\ position' = [position EXCEPT ![self] = Max(foreign) + Cardinality(foreign)]
                                        ELSE /\ TRUE
                                             /\ UNCHANGED position
                                  /\ observed' = [observed EXCEPT ![self] = observed[self]
                                                                            \union {snapshot[self][k] : k \in foreign}]
                             ELSE /\ TRUE
                                  /\ UNCHANGED << observed, position >>
              /\ pc' = [pc EXCEPT ![self] = "Stage"]
              /\ UNCHANGED << mailbox, committed, posted, queue, writer, dirty, 
                              unknowns, snapshot, base, staged >>

Stage(self) == /\ pc[self] = "Stage"
               /\ staged' = [staged EXCEPT ![self] = queue[self]]
               /\ queue' = [queue EXCEPT ![self] = <<>>]
               /\ IF Algorithm = "Current"
                     THEN /\ base' = [base EXCEPT ![self] = position[self]]
                          /\ position' = [position EXCEPT ![self] = position[self] + Len(staged'[self])]
                     ELSE /\ base' = [base EXCEPT ![self] = MaxOr0(DOMAIN snapshot[self] \union {position[self]})]
                          /\ UNCHANGED position
               /\ pc' = [pc EXCEPT ![self] = "Commit"]
               /\ UNCHANGED << mailbox, committed, observed, posted, writer, 
                               dirty, unknowns, snapshot, low, received >>

Commit(self) == /\ pc[self] = "Commit"
                /\ LET keys == (base[self] + 1)..(base[self] + Len(staged[self])) IN
                     LET writes == [k \in keys |-> staged[self][k - base[self]]] IN
                       LET conflict == /\ Backend = "ScanConflict"
                                       /\ \E k \in dirty[self] : k >= low[self] IN
                         \E unknown \in IF unknowns < MaxUnknown /\ staged[self] /= <<>>
                                        THEN BOOLEAN ELSE {FALSE}:
                           /\ IF ~conflict
                                 THEN /\ mailbox' = writes @@ mailbox
                                      /\ committed' = (committed \union {staged[self][i] : i \in 1..Len(staged[self])})
                                      /\ dirty' = [n \in Nodes |->
                                                     IF n = self THEN dirty[n] ELSE dirty[n] \union keys]
                                 ELSE /\ TRUE
                                      /\ UNCHANGED << mailbox, committed, 
                                                      dirty >>
                           /\ IF conflict \/ unknown
                                 THEN /\ queue' = [queue EXCEPT ![self] = staged[self] \o queue[self]]
                                      /\ UNCHANGED << observed, position >>
                                 ELSE /\ IF Algorithm = "Fixed"
                                            THEN /\ position' = [position EXCEPT ![self] = base[self] + Len(staged[self])]
                                                 /\ observed' = [observed EXCEPT ![self] = observed[self]
                                                                                           \union {snapshot[self][k] : k \in received[self]}]
                                            ELSE /\ TRUE
                                                 /\ UNCHANGED << observed, 
                                                                 position >>
                                      /\ queue' = queue
                           /\ IF ~conflict /\ unknown
                                 THEN /\ unknowns' = unknowns + 1
                                 ELSE /\ TRUE
                                      /\ UNCHANGED unknowns
                /\ IF writer = self
                      THEN /\ writer' = NoNode
                      ELSE /\ TRUE
                           /\ UNCHANGED writer
                /\ snapshot' = [snapshot EXCEPT ![self] = <<>>]
                /\ low' = [low EXCEPT ![self] = 0]
                /\ received' = [received EXCEPT ![self] = {}]
                /\ base' = [base EXCEPT ![self] = 0]
                /\ staged' = [staged EXCEPT ![self] = <<>>]
                /\ pc' = [pc EXCEPT ![self] = "Idle"]
                /\ UNCHANGED posted

Worker(self) == Idle(self) \/ Begin(self) \/ Scan(self) \/ Stage(self)
                   \/ Commit(self)

Next == (\E self \in Nodes: Worker(self))

Spec == Init /\ [][Next]_vars

\* END TRANSLATION

(***************************************************************************)
(* Every message whose commit was applied is still in the mailbox.         *)
(***************************************************************************)
NoOverwrite ==
    \A id \in committed : \E k \in DOMAIN mailbox : mailbox[k] = id

(***************************************************************************)
(* No node has moved its read position past a message that it has not      *)
(* passed to its observers. Such a message would never be read.            *)
(***************************************************************************)
Passed(n, k) == IF Algorithm = "Current" THEN k < position[n]
                                         ELSE k <= position[n]
NoSkip ==
    \A n \in Nodes : pc[n] = "Idle" =>
        \A k \in DOMAIN mailbox :
            (Sender(mailbox[k]) /= n /\ Passed(n, k))
                => mailbox[k] \in observed[n]
Symmetry == Permutations(Nodes)
=============================================================================
