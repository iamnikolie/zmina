# Delivery crash checks

Run offline with Python 3, Java and a local TLC distribution. The runner was
checked with tla2tools 1.7.4. It keeps TLC output in temporary directories.

```sh
TLA_JAR=/path/to/tla2tools.jar python3 tools/deliverymodel/check.py
```

The runner checks both safe configurations and deliberate faults. Unexpected
violations, a missing counterexample and tool failures all fail the command.

## Scope

`Queue.tla` models a single crew writer holding the state lock through a
batch. Two FIFO lines can travel separately or together. They keep separate
reader IDs. A wire attempt belongs to one reminder wave. A peer can show an
attempt independently of the sender, lose its receipt, or disconnect. A reader
can acknowledge an earlier wave after a reminder was queued. Interruptions
can happen before the write or between the write and the following save.
Restarts, receipt loss and disconnections can repeat.

The reservation replaces the selected queue prefix with an inspection hold
on disk until the outcome is saved. A definitive refusal permits retry. A
positive receipt can release a hold. Missing evidence alone cannot. TLC checks
that each line has one disposition, no closed ID is reactivated, seen lines
have a corresponding attempt and automatic restart never repeats a write in
the same wave. The old queue protocol and a policy that retries on missing
evidence each violate the last property.

`Identity.tla` isolates the writer that exposed a fresh S-ID before its normal
save. It then allocates up to 256 additional lines and receives the old ack.
Persisting the counter before exposure prevents the ack removing a different
line. A control that loses the counter removes the new line. A second control
shows why the bounded ack table cannot promise indefinite retention.

## Limits

These are finite safety checks on an abstraction. Holds can remain indefinitely.
There is no fairness assumption, guarantee that a reader acts, or guarantee
that the peer executes a request once. In particular, manual overrides,
ordinary session turnover after a committed post, partial terminal input,
physical disk failure and multiple writers without a common lock are outside
the model. A receipt is per line in the model. This permits independent
observations of joined parts, while a real positive wire receipt covers the
whole batch. See `internal/shift/intent_test.go` for concrete crash cuts,
restart from a temporary state file and the dispatcher repeat-limit fixture.
