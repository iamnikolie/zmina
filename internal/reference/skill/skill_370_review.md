## Review — the loop zmina runs

`auto_review: on` in the crew file has zmina run the review of a role's finished work itself, so the dispatcher is not woken
for each step. Off when the key is absent, and then nothing here happens. `auto_review: {rounds: 3}` sets how many reviews of one
task zmina makes (1 to 5, default 2); another key in the block is an error. It needs a `review:` rule in `routes:`, which says who
reviews (see Routes); without one the key does nothing, and `zmina doctor` says so in a `review` line (with one, the line names the
reviewers, and warns when the rule lists no seat of another model family than one a role of the crew runs: that role's work waits for a reviewer). Take the key or the rule away while a review is open and the loop stops with it: nothing it did is undone, and none of
its lines is held back any more.

- **Due.** A role (`$ZMINA_ROLE`) that closes as done a task with a worktree, which is no review itself, makes its closing "review
  due" (`task show`: `review: round 1 due`). The packet of such a task tells the worker to close it after saving its result: the
  review starts on the close. The dispatcher closing another role's worktree task is that role's close, reviewed the same, unless
  it closes it with `--no-review` (it was reviewed already, or it is no code). A head a review accepted is not reviewed again:
  the task reopened and closed with no new commit makes no review (the log says `no review: <commit> was accepted by T-n`);
  a review keeps the commit it is of (`review.head`). The owner's own close, the dispatcher's close of its
  own task, a task with no worktree and a close past the rounds are as they always were. A shared Codex daemon's tools carry no `$ZMINA_ROLE` but their thread: a close whose `$CODEX_THREAD_ID` is a
  Codex seat's live thread is that seat's, and reviewed; a thread no seat runs (a child thread, the owner's own Codex) closes as
  `codex-thread`, which is a role's close and reviewed, where the crew has a seat on the daemon, and as the owner's hand, no review, where it has none.
- **The review task.** zmina makes it for the seat the review rule picks: `first` for the first review, `again` for the later rounds,
  never the author, a copy of the author, nor a seat of the author's model family (a busy reviewer's free seat of the same plan is
  never either): a Claude author's work is reviewed by a Codex seat and the other way round, round 1, round 2 and the dispatcher's
  close alike, with the family read from the crew file (Routes, rule 5). The rule's `same_family: on` lets a separate seat of the
  author's family review as well; the author and its copies never. Only the
  review rule answers: when it finds no seat, or the busy rule gives the work to the author's own seat, nobody is picked (waits
  for a seat, below). A review made by hand beside it is refused: `task new … --kind review --of T-14` of a role's worktree task
  that is still open (its review comes on its close) or whose review zmina has due or under way exits with an error that says so. A copy the routes name is not made: the task goes to its base
  seat and queues. The task has the repo and project of the work and no worktree of its own, a text that says what was asked, the
  criteria, the worktree and the `git diff` to read, the author's result and check, zmina's marks on that result made anew when the
  review is (what it did not see itself listed first, so the reviewer starts from it: Task results, Marks), and (round 2 on) the review before it; and it is
  handed out, a down seat being started on it as `up --task` does. A seat is not started while the shift is stopped, when it is asleep or
  broken, when its plan is held, or when it holds other work (with `reconcile: assign` also when it was put down by hand, is going down or
  past its `expires`, or the crew is retired: Reconcile): the usual note about a task a down role never took follows. Events: `route` and `review`.
- **The verdict.** The reviewer closes the task: `zmina task done T-15 --verdict accept|reject [--note "<one line>"] [--result <file>]`.
  A review closed as done with no `--verdict` is refused; a reject needs a note or a saved result; a second, different verdict is
  refused; `--verdict` on a task that is no review is an error. The owner and the dispatcher `--force` a review closed with none,
  recorded as `unchecked` (it is then a review with no verdict, below).
- **Accept.** One quiet line for the dispatcher, an `FYI` that waits up to 6 hours for another line to go with: `reviewer: T-14
  accepted in review T-15 (round 1): <note> (zmina task show T-14)`. The task stays done; merging is the dispatcher's.
  The task's filer (the role that ran `task new`) is told too, once, when it is a role of this crew here other than the
  dispatcher and the author: one line queued for it from zmina about the task, as `send --when-idle --task` queues one (acked
  by its S-id, marked when it crossed a newer line on the task): `T-14 accepted in review T-15 at 1a2b3c4d: <title>; it is not
  merged yet (zmina task show T-14)`, or `the merge loop takes it` when the crew's loop runs for the task's repository. No
  line for the owner's hand, zmina itself, a role gone from the crew file, a copy gone down, or one on another node or moving
  there; a line the queue refuses is an event (`review-filer`), and the close prints `review: told lead, who filed T-14`.
  The accept's F lines marked `minor` are not lost: zmina parks them in one open item per repository in `zmina later`, `Minor review
  findings: <repo>`, a line each (`- T-14 api/login.go:40 — text`); see them with `zmina later ls --full`. Event `review-minors`; a
  result that does not split never holds the verdict back. The review's text asks for it: with minor findings the reviewer writes
  each as its own line, `F<n> — minor — <file:line> — <text>`, in the note (one per line) or in the result; the note is read beside
  a result that has none. Only that form parks anything: a note that says `1 minor deferred: the comment lags the code` and no F line
  parks nothing, and zmina says so, once for the review: the event `review-minors` (`minors named but not in F-line form, nothing
  parked`) and one line on the closing command's stderr that tells the form. It listens for `<n> minor deferred`, `<n> minor
  findings` and `minor(s) deferred` (not `0 minor findings`, nor after `no` or `without`) in the note and in the result's sections.
- **Reject.** zmina reopens the author's task with the reviewer's note (`review T-2 by reviewer rejected this (round 1 of 2,
  reviewed at 0123456789ab): …`), hands it out again and starts the author's seat when it is down. `reviewed at` is the first 12
  hex of the head the review was of (its `review.head`): the base the author's fix is measured from, `git diff <it>..HEAD`. A
  review with no head recorded names none, and the note is as before. The author fixes it in the same worktree and closes it again: the
  close is reviewed again, the next round. When the seat cannot be started (the reasons above) the task stays open and the
  dispatcher gets one note, once: `T-1 reopened after a reject in review T-2, dev not started: <why>; zmina up dev --task T-1`.
  Otherwise the dispatcher hears nothing. Rejected in the last round: one note to act on, `review of T-1 did not converge after 2
  rounds: …`, and the task stays done, as the author left it. A reject of a task whose worktree is gone, or that is no longer waiting
  on the review (the owner reopened it meanwhile), reopens nothing and is told once.
- **Verify** (`auto_review: {verify: on}`, off by default; absent or `off`, nothing in this item happens and the loop is as the
  rest of this section says). A reject's findings are checked against the code before the author gets them. The review's text asks
  the reviewer to number each finding once, at the start of its own line of the result: `F1 — major — path/file.go:42. What is
  wrong and what to change.` A finding of security, data loss or a broken build is marked after its severity, `F2 — major
  [security] — path/file.go:7. …` (classes `security`, `data-loss`, `build`). zmina splits them from the review's result (its sections in order; with no result, its note): a finding
  runs from its `F<n>` line to the next one or the end of its section, cut at 1000 characters. On the reject zmina makes a verify task
  (`verify: {of, task, round, head, findings}`, no worktree) for a seat of the review rule (`first`, then `again`) that is neither the
  reviewer, the author nor a copy of either, is not placed on another node and can take work: one of the third model family, neither
  the reviewer's nor the author's, first (claude's work a codex seat reviewed, a gemini seat verifies), then one of another model
  family than the reviewer's, else another seat of the reviewer's own family, a fresh conversation (`family: same` in the event and the
  record, `other` otherwise); idle, else down (started), else busy. Accepts are not verified. Its text has the work's
  title and criteria, the worktree and the reviewed head to read (`git show <head>:<path>`, `git diff <base>...<head>`) and the
  findings quoted: not the reviewer's summary or note. The verifier gives each finding one verdict, `confirmed` (the problem is there
  and fixing it changes what the code does or guarantees), `unconfirmed` (the code does not show it), `cosmetic` (naming, wording,
  comments, style only) or `fixed` (handled at the head), and closes the task with them: `zmina task done T-3 --findings <json file>`,
  `[{"id":"F1","verdict":"confirmed","why":"<one line>"}, …]`, one for every finding and a `why` for each one not confirmed. A missing,
  unknown or doubled id, or another verdict, is refused; `--findings` on a task that is no verify is an error; the owner and the
  dispatcher `--force` one closed without (unverified, below). Meanwhile the author's task stays done. Two guards, applied with the
  outcome (the close keeps the verdicts as given): a finding marked `[security]`, `[data-loss]` or `[build]` reaches the author
  whatever its verdict, quoted as `(unconfirmed by the verifier; sent for its security mark) F1 — …` when not confirmed; and an
  `unconfirmed` or `fixed` whose `why` names nothing at the head that shows it (a `path:line`, or a command in backticks) counts
  as confirmed. Both are recorded (`review.verify.kept`: id, verdict, why, `because`: the class or `no-evidence`).
  - **Some confirmed.** The task is reopened as for a reject, with a note that quotes the confirmed findings whole and only counts the
    rest: `The review by reviewer rejected this (round 1 of 2, reviewed at 0123456789ab); a second seat checked its findings against the code: 1 of 3 findings
    confirmed and sent, 2 held back (cosmetic 1, fixed 1). Those held back are recorded for the owner and not sent. Fix these: F1 — …`.
    It names neither the review, the verify task nor the reviewer's note, and the author's own `task show` does not either (its
    `review-reopened` event: `rejected in round 1 of 2: 1 of 3 findings confirmed and sent, …`): nothing the author is handed leads to
    a held-back finding. The review's `task result` still reads it. The next round's
    review is told which were sent (`verify T-3 confirmed F1 and held back the rest`) and, for every earlier round, which were
    checked and held back, by id, verdict and the verifier's why, not their text (`Checked against the code by a verifier and held
    back, not sent to the author: T-2 F2 cosmetic: "…". Do not raise them again unless the head changed what they point at.`); in
    the last round the did-not-converge note says the counts.
  - **All held back.** The review does not reject: the task stays done, and the dispatcher gets one quiet line, as for an accept:
    `reviewer: T-1 passes review T-2 (round 1): its 3 findings held back by verify T-3 (unconfirmed 1, cosmetic 1, fixed 1) (zmina
    task show T-2)`. The head counts as accepted: closed again with no new commit it is not reviewed again, and the merge loop merges it as
    an accepted one. It spends the round it is in and ends the loop, in the last round too.
  - **The worktree is kept.** `task gc` leaves the worktree from the reject's close until its verify is decided (up to 1 h before a
    verify task is made), and after a decision to reopen until the task is reopened.
  - **Unverified.** The findings do not split (no `F1` line, an id twice, more than 20), no seat can verify, the verify task is closed,
    dropped or parked without verdicts, or none come in 1 h (the beat then drops it): the reject goes to the author exactly as without
    the key, and that is recorded.
  - **Where it shows.** On the review task, `review.verify: {task, outcome: pass|reopen|unverified, why, findings, sent, held: [{id,
    verdict, why}], kept, family}`, written before it is acted on (a crash acts on it again, and it is decided once). `task show T-2`: `verify: T-3
    · 1 of 3 findings sent (F1), 2 held back (F2 cosmetic, F3 fixed)` (then `; sent although not confirmed: F4 fixed but security`
    and `; verified by the reviewer's model family` when so), `verify: all 3 findings held back by T-3 (…): the review
    passes`, `verify: not verified: <why>; the findings went as written` or `verify: T-3 under way: 3 findings`; `task show T-3` each
    verdict and its why. Events: `review-verify` (made: how many, of which review, at which head, the seat and why), `review-held`
    (the outcome), `review-unverified` (why). The share held back over a window: `zmina usage` (Usage). A verify task gives no result
    or done line of its own.
  - **Cost.** Only a reject whose findings split pays: one more task, which reads the cited lines at the head rather than the whole
    change (roughly a third to a half of the review's tokens), and up to an hour before the author has it. An accept costs nothing
    more. `zmina doctor`'s `review` line says `verify on`, and warns when the review rule names one seat (nobody can verify).
- **Plant** (`auto_review: {verify: on, plant: 10}`, off by default; `plant: off` or absent, nothing in this item happens). One
  round-1 review in every `plant` (2 to 100) reads a copy of the work with one known defect planted in it, so that each reviewer
  seat and model is scored by what it catches. It needs `verify: on`: the planted defect is taken out of the findings by the
  verify step, and a crew file with `plant` and no verify is refused (`auto_review plant needs verify: on`). The defect is
  mechanical, never a model's: one mutation on one line the change adds, in a source file that is no test, outside strings and
  comments (`<` and `<=`, `>` and `>=`, `==` and `!=`, `&&` and `||`, `true` and `false`, `+ 1` and `- 1`, a `!` dropped). Exactly
  one review of each window of `plant` is planted, drawn as they come, so the count tells no seat which one it reads; a change
  with no line to plant in takes none and leaves the window open. A review is counted once its task is made. A finding names the
  plant when it cites its file (the path or its tail) and a line within 3 of it, or a range of at most 6 lines that comes that
  near (a wider range is about a function or a file and names nothing); of several, the closest. It is the plant's for sure
  (tight) when it cites the plant's line alone, or comes within a line of it and quotes the operator or word the plant changed
  (`<=`, `&&`, `false`, …). A mutation may turn a wrong line of the author's into a right one (an off-by-one `<` made `<=`): an accept is
  then scored missed; rare, and not guarded. `zmina doctor`'s `review` line says `plant 1 in 10`.
  - **The copy.** The planted review reads a review copy, not the author's worktree: a `git clone --shared` of the work's
    repository at `worktrees/.review/<random key>/<the work's worktree name>`, so the path names no review, with no remote, on a
    branch named as the work's at the reviewed head, its base branch at the base's commit, and the defect amended into the head
    commit with its message, author, dates and committer kept, so `git diff <base>...HEAD`, `git log` and `git log <branch>` read as
    in the work. The planted commit is written only into the copy's own objects: no ref or object of the work's repository changes,
    and nothing in the copy can reach the author's branch. The review's text names the copy where it names a worktree, and the
    copy's head where its check line names the work's; it says nothing of a plant. What still differs: the copy's head sha and its
    path. The review's `review.head`, the author's result and zmina's marks name the work's head, whose commit the copy shares: a
    reviewer that reads that commit rather than the copy's `HEAD` reads the work without the plant, and is scored as if it had read
    the plant. The copy is made, and its record kept in `plants/pending/<task id>.json`, before the review's task: a review that
    could not be made counts nothing, and its next try takes the same copy, with no new draw; the beat takes away a pending plant
    whose task no longer waits for that review, or one over 48 hours old. A step that fails (the change does not read, the copy
    cannot be made) is an event `review-plant`, `no plant: <why>`, and the review reads the work. A record that cannot be saved once
    the review is made is told to the dispatcher once: that review's plant is neither taken out nor scored.
  - **The record.** `plants/<review id>.json` in the crew's directory while the review is open, `plants/done/<review id>.json`
    once it is decided and its copy gone, so that the beat reads only the open ones (not on the task, so the review's `task show`
    does not say it): the review, the task, the round, the seat, its model (the crew file's `model`, else its family) and family, the copy, the
    work's head and the copy's, the defect (`file`, `line`, `kind`, `before`, `after`) and when it was made. `plants/count.json` is
    how many round-1 reviews were counted and the window last planted.
  - **The verdict.** When the review is closed, the record gets its outcome, when, and why: `caught` (a finding of the reject
    names the plant, or an accept's finding does; the record keeps its id), `missed` (an accept, or a reject, with no finding at
    the plant), `unread` (the
    reject's findings do not split, so whether one names it is not known) or `void` (closed with no verdict, dropped, parked, or
    its task is gone: it scores nothing). The finding that is the plant's for sure is taken out before the verify task is made: the
    verifier never reads it and the author is not told of it, nor counted it. One that only comes near the plant is scored caught
    but goes to verify like any: the verifier checks it against the work, where the plant is not, so a real finding next to the
    plant still reaches the author. A reject whose only finding is the plant's for sure passes
    as one whose every finding was held back, with no verify task: `T-1 passes review T-2 (round 1): its only finding named the
    defect zmina planted in the copy it read`, and `task show T-2` says `verify: its only finding named … : the review passes`.
    A reject whose findings do not split reaches the author as written, with a sentence saying which line of the copy was not the
    work's. The copy is removed with the outcome, and the record moved to done. Event `review-plant` on the review, e.g. `caught: lt-to-le at api/limit.go:3, by
    reviewer (gpt-6) in F1`. The ticker's beat sweeps the plants of reviews the loop did not reach (a review whose task was
    reopened by hand, or is gone) and removes any decided plant's copy that is still there.
- **Sample** (`auto_review: {sample: 4}`, off by default; docs/review-sampled-depth.md). A round-1 review's author (its base seat)
  is **trusted** when the round-1 reviews of its last 5 reviewed tasks each passed it (an accept, or all findings held back by
  verify) and none of its tasks failed a check after merge in 7 days. Its work gets one round (`review.depth: light`): a reject
  reopens nothing and is told once (`T-1 had one round of review, its author dev being trusted …; zmina task set T-1 open has its
  fix reviewed in round 2`); its works ask the owner, as with `rounds: 1`. One in `sample` (2 to 20) is drawn for a deep
  check (`deep`): the crew's rounds, and a text to run the check and read past the diff. Others: the crew's rounds.
- **Waits for a seat.** No seat takes the review: one note to act on, once, `review of T-1 waits for a seat: <why>; zmina makes it
  when one is free, and gives up after 24h (…)`. Do not make the review by hand: the one zmina makes would come on top of it. The
  ticker asks again each beat for 24 hours from the close, and `task gc` leaves the worktree meanwhile; then one last note,
  `review of T-1 given up: no seat took it in 24h`, and the due review is dropped from the closing, so that nothing waits on it and
  the worktree is collected as any. The owner or the dispatcher ends it sooner by closing the task again with something to say,
  `zmina task done T-14 --note "<why>"` (a bare `task done` on a done task changes nothing, and a role's does not end the review).
- **No verdict.** A review that was closed without one, dropped or parked: one note to act on, once, `review of T-14 has no verdict:
  …`, naming the command to make a review by hand (it is outside the loop: it has no review of its own to be closed on, and zmina
  makes no second one by itself). A review reopened after that (`zmina task set T-15 open`) has its verdict acted on as any. A
  parked review taken from the later list (`later take L-n <role>`) is the same review again, same round, with its text for its new id,
  and the task it is of follows it; taken by the author's own seat, or with the key off, it is a plain task.
- **A review of a branch.** `zmina task new [--route | <role>] --kind review --branch <b> [--repo r] <asked...>`: a review of a
  whole branch (an integration branch such as `next`, many tasks landed in it), not of one task: zmina reads the branch's head in
  the repo itself, now, and the task keeps `review: {branch, head, round}`; the review is of that head only. `--repo` names the
  repository, else the one the current directory is in (its main checkout, so that a review filed from a worktree names the
  repository). `round` is one over the reviews of the branch filed before (dropped ones aside) whose head the branch still has and
  the repository's current branch has not: the reviews of this batch; once main has the batch, the next starts at 1. The title,
  unless given: `Review of next at <head>`. The seat's packet says what it reviews and that it closes it with `zmina task done T-n
  --verdict accept|reject`, as any review. A branch that moved before the close has a head the review never read: the close says
  so (`review: next moved from <filed> to <now> since T-n was filed: … does not count for <now>`), the review keeps the head it
  read, and a new review of the head the branch has now is filed. Event `review-verdict` keeps the verdict, the branch, the head
  and, moved, the head the branch had at the close. It is no part of the review loop (`auto_review`): the close tells the
  dispatcher with its verdict, like any task, and nothing is done with it but that. The routes do not keep the seats that built
  the batch off it (they know only one task's author, `--of`): the accept rule's `reviewer` fact checks it. Refused with `--of`,
  `--rereview`, a kind other than review, a branch the repo lacks, or a role placed on another node (a branch review is filed on
  the node that has the branch). A parked branch review taken from the later list is the same review: the branch, the head it was
  filed at, its round.
- **Where it lives.** The round and what is due are in the task files: the review task has `review: {of, round, verdict}` (a review
  of a whole branch `review: {branch, head, round, verdict}`, see the accept rule), and the
  author's closing `review: {round, task}`; the round is one over the highest round made of the task. What the loop has already told
  the dispatcher is kept in `state.json`'s `record_notified` (an existing map: `review/<id>`, `review-noverdict/<id>`,
  `review-stalled/<task>/<round>`, `review-reopened/<task>/<round>`, `review-giveup/<task>/<round>`), so no line is told twice and no
  field was added. One step does it all and does nothing twice: it runs inside the close (also when the task was done already)
  and in the ticker's beat, which finds what a crash left.
- **What the dispatcher stops hearing.** With the loop on, the result-ready line of a worktree task waits for its close (at most 30
  minutes after the result was saved: then it goes, as it does without the loop; a task waiting on the owner is never held), and a
  task closed with its review due, and a review task, give neither that line nor `T-n done`: the lines above are the news. A task the
  owner or the dispatcher closes, or a close past the rounds, is told as before. With the key off, or no review rule, nothing is held
  back: a review task still on the ledger closes as any task, its line says the verdict (`reviewer: T-15 done (accept): <note>`).
  Do not make review tasks for worktree tasks yourself.

Every zmina that works the crew's directory (ticker, courier, roles' sessions, the owner's shell) must be this build or newer before
`auto_review` is set: an older one only warns of the unknown key, and drops `review` from a task file it rewrites, so a review task
loses its gate and the author's closing its due review. The same holds for `verify`: an older one drops `verify` from a task file, so a verify task
loses its gate and a review the record of its findings.

