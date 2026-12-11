------------------------------ MODULE Identity ------------------------------
EXTENDS Naturals, FiniteSets

\* One sender stops after exposing a fresh ID. Subsequent allocations may
\* fill and then roll the real 256-entry pending-ack window. A late ack
\* targets only the exposed ID, even after eviction.
CONSTANTS ReserveFirst, Limit, NewLines
VARIABLES phase, counter, live, newer, lost, wrong
vars == <<phase, counter, live, newer, lost, wrong>>

Init ==
    /\ phase = "before" /\ counter = 0
    /\ live = {} /\ newer = {} /\ lost = {} /\ wrong = FALSE

ExposeAndCrash ==
    /\ phase = "before" /\ phase' = "running"
    /\ counter' = IF ReserveFirst THEN 1 ELSE 0
    /\ live' = IF ReserveFirst THEN {1} ELSE {}
    /\ UNCHANGED <<newer, lost, wrong>>

Add ==
    /\ phase = "running" /\ Cardinality(newer) < NewLines
    /\ counter' = counter + 1
    /\ newer' = newer \cup {counter'}
    /\ LET evict == IF Cardinality(live) = Limit THEN {counter' - Limit} ELSE {}
       IN /\ lost' = lost \cup evict
          /\ live' = (live \ evict) \cup {counter'}
    /\ UNCHANGED <<phase, wrong>>

LateAck ==
    /\ phase = "running"
    /\ phase' = "closed"
    /\ live' = live \ {1}
    /\ wrong' = (1 \in live \cap newer)
    /\ UNCHANGED <<counter, newer, lost>>

Next == ExposeAndCrash \/ Add \/ LateAck \/ (phase = "closed" /\ UNCHANGED vars)
NoMisack == ~wrong
NoReuse == 1 \notin newer
Bounded == Cardinality(live) <= Limit
AllUnackedRetained == lost = {}
=============================================================================
