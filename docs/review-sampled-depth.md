# Sampled review depth

Status: built behind `auto_review: {sample: N}`, off unless the crew file sets it.

## The problem

`auto_review` gives every role the same rounds (default 2): a reject reopens the author's task and its fix is reviewed
again, up to the cap. A role whose work keeps passing review is spent on as much oversight as a new one. The review is
the crew's dearest step after the work itself, and the oversight a role needs follows what its work has shown, not a
fixed number.

## The idea

A role whose "done" has held lately is **trusted**: its work gets **one round**. One trusted task in `sample` is drawn
at random and gets a **deep check** instead: the crew's full rounds, and a review asked to go past the diff. Every
other role keeps the crew's rounds, exactly as without the key.

The deep check is the audit of the trust. A trusted role earned its trust by passing the usual review, so auditing it
with the same review adds nothing; the drawn one reads deeper, and a reject there takes the trust away for the next
tasks. The draw is random so no role can tell which of its tasks is the deep one.

## Trust signals

Read from the ledger (the task files), when a round-1 review of the role's work is about to be made. The role is the
author's base seat (`dev#2` is `dev`): copies run the same model and kit.

1. **Accepted first time.** The role's last **5** tasks the loop reviewed (by their round-1 review, newest first, one
   per task, reviews with no verdict skipped): each round-1 review accepted, or rejected with every finding held back
   by verify (`review.verify.outcome: pass`, a plant's finding included). One reject, a verify that reopened, or an
   unverified reject in the window is enough to lose it. Fewer than 5 reviewed tasks: a **new role**, not trusted.
2. **After-merge checks held.** None of the role's tasks has a failed after-merge check (`after_merge.ran` failed,
   not an environment fault) whose run started in the last **7 days**, whichever task it was. A check that has not
   run, was ended, or could not run says nothing. A passing check adds nothing either: most tasks have none, and a
   check the author set itself is its own word.

Both must hold. A reject of the role's work, or a failed after-merge check, is therefore felt on its next task.

## The sample rate

`auto_review: {sample: N}`, N from 2 to 20: each trusted task has one chance in N of being drawn for a deep check,
drawn on its own (no window: the rate is an expectation, not a quota). `sample: 4` is the suggested start: a quarter of a
trusted role's work is still read to full depth. `sample: off` or absent: the loop is as before, every role on the
crew's rounds.

## What each task gets

| author                                     | rounds                              | review text                |
|--------------------------------------------|-------------------------------------|----------------------------|
| key absent                                 | crew's (default 2)                  | as today                   |
| new or untrusted role                      | crew's                              | as today                   |
| trusted role, not drawn (`light`)          | 1                                   | as today                   |
| trusted role, drawn (`deep`)               | crew's                              | as today plus a deep check |

The decision is made when the round-1 review is made, and kept on it (`review.depth: light|deep`; absent for a
task the key did not touch), so a later change of trust or of the key does not change a review under way. `task show`
of the review says it. A review that waits for a seat is not made yet: trust and the draw are read again on each try,
and only the try that makes it counts (still one in N per review made, and only its `sample:` reason is logged).

**Light.** One round: an accept ends the loop as always. A reject in that round is the last, as with `rounds: 1`:
the author's task stays done and the dispatcher gets one note (`T-1 had one round of review, its author dev being
trusted (auto_review sample), and T-2 rejected it: …`), which says that reopening the task (`zmina task set T-1 open`)
has its fix reviewed in round 2. As with `rounds: 1`, the owner is also asked about each open work the task is a step
of (a decision that holds the work): a step that is not reopened would otherwise let its work close as done with the
step rejected. Every task made with `task new` is a step of a work (its own when no other), so this is the usual case;
it stays rare, since the reject ends the role's trust: at most one light reject per five passed reviews. The dispatcher
reopening the task carries the work on. The reject also ends the role's trust for its next tasks.

**Deep.** The crew's rounds; the review's text adds a paragraph: this review is a deep check, so beyond the diff run
the task's check yourself, read the callers of what changed, and try the edge cases the criteria name before the
verdict.

## What stays two rounds (the crew's rounds)

- A new role (fewer than 5 reviewed tasks), and any role not trusted (a reject or reopening verify in its last 5, a
  failed after-merge check in 7 days).
- Every drawn task of a trusted role.
- Round 2 and after: a light task the dispatcher reopened after its one-round reject is reviewed on the crew's rounds.
- A step of a work whose `--review` says fewer rounds keeps the fewer (the fewest wins, as before); light never raises
  rounds.
- Reviews of a whole branch, workers' tasks (their lead reviews), and every close the loop does not review are outside
  the key, as today.

## What does not change

- Off unless the crew file sets the key: review oversight never drops by itself.
- The planted defect (`plant`) is independent: a light or deep review may be planted, and its copy is made, read and
  removed as before. The planted copy never reaches the author's branch: nothing here touches it.
- Verify, the family rule, the seat picked, the waits and the stalls are as they are.
- Reviewer scores from the plants do not yet feed the routes' review rule (a separate step: a pure route input in
  `internal/route`).

## Where it lives

- `internal/crew/autoreview.go`: the `sample` key (`AutoReview.Sample`, `Crew.AutoReviewSample`).
- `internal/cli/tasking/review_sample.go`: the trust rule (`roleTrusted`, pure over the task files and a clock), the draw
  (`sampleDraw`, a test sets it) and the depth (`reviewDepth`), and the rounds a task's review runs on
  (`sampledRounds`).
- `internal/cli/tasking/review.go`: `startReview` decides the depth of a round-1 review and records it; `reviewStep` and the later
  list's take read it back; `reviewReopen` words the one-round reject.
- `internal/task`: `Review.Depth`, optional; an older build drops it from a review it rewrites, and that review is
  then on the crew's rounds.
