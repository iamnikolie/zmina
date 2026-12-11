------------------------------ MODULE Queue ---------------------------------
EXTENDS Naturals, Sequences, FiniteSets

\* Two S-IDs in one crew, one locked writer and a separate receiver.
\* A request can contain both IDs. A reminder reuses its S-ID but has a
\* different wire identity, represented by <<S-ID, reminder number>>.
CONSTANTS ReserveFirst, RetryMissing, MaxReminders
Ids == {1, 2}
VARIABLES queue, batch, phase, posted, held, seen, acked, wave, calls,
          receipts, connected, replay
vars == <<queue, batch, phase, posted, held, seen, acked, wave, calls,
          receipts, connected, replay>>
Members(seq) == {seq[j] : j \in 1..Len(seq)}
Active == Members(batch)
Queued == Members(queue)
Attempt(i) == <<i, wave[i]>>
Idle == phase = "idle"

Init ==
    /\ queue = <<1, 2>>
    /\ batch = <<>>
    /\ phase = "idle"
    /\ posted = {} /\ held = {} /\ seen = {} /\ acked = {}
    /\ wave = [i \in Ids |-> 0]
    /\ calls = {} /\ receipts = {}
    /\ connected = TRUE /\ replay = FALSE

\* Select a FIFO prefix. Retain all other work. Under the old protocol
\* the in-memory selection was lost on crash and the saved queue returned.
Reserve ==
    /\ Idle
    /\ \E n \in 1..Len(queue) :
        /\ batch' = SubSeq(queue, 1, n)
        /\ queue' = SubSeq(queue, n+1, Len(queue))
    /\ phase' = "intent"
    /\ UNCHANGED <<posted, held, seen, acked, wave, calls, receipts, connected, replay>>

\* Only a definitive refusal before any write is automatically retryable.
Refuse ==
    /\ phase = "intent"
    /\ phase' = "idle" /\ queue' = batch \o queue /\ batch' = <<>>
    /\ UNCHANGED <<posted, held, seen, acked, wave, calls, receipts, connected, replay>>

Write ==
    /\ phase = "intent" /\ connected
    /\ phase' = "sent"
    /\ replay' = (replay \/ \E i \in Active : Attempt(i) \in calls)
    /\ calls' = calls \cup {Attempt(i) : i \in Active}
    /\ UNCHANGED <<queue, batch, posted, held, seen, acked, wave, receipts, connected>>

Save ==
    /\ phase = "sent"
    /\ posted' = posted \cup Active
    /\ phase' = "idle" /\ batch' = <<>>
    /\ UNCHANGED <<queue, held, seen, acked, wave, calls, receipts, connected, replay>>

Crash ==
    /\ phase \in {"idle","intent","sent"}
    /\ phase' = "down" /\ batch' = <<>>
    /\ held' = IF ReserveFirst THEN held \cup Active ELSE held
    /\ queue' = IF ReserveFirst THEN queue ELSE batch \o queue
    /\ UNCHANGED <<posted, seen, acked, wave, calls, receipts, connected, replay>>

Restart ==
    /\ phase = "down" /\ phase' = "idle"
    /\ UNCHANGED <<queue, batch, posted, held, seen, acked, wave, calls, receipts, connected, replay>>

Link ==
    /\ connected' = ~connected
    /\ UNCHANGED <<queue, batch, phase, posted, held, seen, acked, wave, calls, receipts, replay>>

\* Receipts are external. They can arrive while the writer is down, be
\* lost, or never appear. The absence of one proves no refusal.
Receipt(i) ==
    /\ Attempt(i) \in calls
    /\ receipts' = receipts \cup {Attempt(i)}
    /\ UNCHANGED <<queue, batch, phase, posted, held, seen, acked, wave, calls, connected, replay>>

Lose ==
    /\ receipts # {} /\ receipts' = {}
    /\ UNCHANGED <<queue, batch, phase, posted, held, seen, acked, wave, calls, connected, replay>>

Observe(i) ==
    /\ Idle /\ connected /\ i \in posted \cup held /\ Attempt(i) \in receipts
    /\ posted' = posted \ {i} /\ held' = held \ {i} /\ seen' = seen \cup {i}
    /\ UNCHANGED <<queue, batch, phase, acked, wave, calls, receipts, connected, replay>>

\* A reader can acknowledge a prior attempt even while a later reminder
\* is queued or held. Acknowledgements for closed IDs have no effect.
Ack(i) ==
    /\ Idle /\ connected
    /\ \E w \in 0..wave[i] : <<i, w>> \in calls
    /\ acked' = acked \cup {i}
    /\ posted' = posted \ {i} /\ held' = held \ {i} /\ seen' = seen \ {i}
    /\ queue' = SelectSeq(queue, LAMBDA x : x # i)
    /\ UNCHANGED <<batch, phase, wave, calls, receipts, connected, replay>>

Remind(i) ==
    /\ Idle /\ i \in seen /\ wave[i] < MaxReminders
    /\ queue' = Append(queue, i) /\ seen' = seen \ {i}
    /\ wave' = [wave EXCEPT ![i] = @ + 1]
    \* Older receipts cannot settle the next attempt.
    /\ receipts' = receipts \ {Attempt(i)}
    /\ UNCHANGED <<batch, phase, posted, held, acked, calls, connected, replay>>

\* Deliberately faulty control, as if a missing receipt proved non-delivery.
Guess(i) ==
    /\ RetryMissing /\ Idle /\ i \in held /\ Attempt(i) \notin receipts
    /\ queue' = Append(queue, i) /\ held' = held \ {i}
    /\ UNCHANGED <<batch, phase, posted, seen, acked, wave, calls, receipts, connected, replay>>

Next == Reserve \/ Refuse \/ Write \/ Save \/ Crash \/ Restart \/ Link \/ Lose
        \/ \E i \in Ids : Receipt(i) \/ Observe(i) \/ Ack(i) \/ Remind(i) \/ Guess(i)

NoReplay == ~replay
NoSilentLoss ==
    /\ Queued \cup Active \cup posted \cup held \cup seen \cup acked = Ids
    /\ Len(queue) + Len(batch) + Cardinality(posted) + Cardinality(held)
       + Cardinality(seen) + Cardinality(acked) = Cardinality(Ids)
NoReopenedAck == acked \cap (Queued \cup Active \cup posted \cup held \cup seen) = {}
Evidence ==
    /\ receipts \subseteq calls
    /\ \A i \in posted \cup seen : Attempt(i) \in calls
    /\ \A i \in Ids : wave[i] \in 0..MaxReminders
=============================================================================
