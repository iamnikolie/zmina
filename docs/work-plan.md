# Work model: plan

Everything lands on one branch. Nothing is released until the owner says so.

Status marks: `[ ]` not started, `[~]` in progress, `[x]` done on the branch. The log at the end says what landed
when.

A *work* is an outcome the owner receives: a released version, a sent letter, a finished document. It holds steps
(one role each) and other works. It is going, waiting (on the owner, on an answer from outside, on another work, or
on a date), done, or dropped. The rules are in [work-rules.md](work-rules.md).

## 1. The work record

- [x] 1. Add the work record: a title that says what changes for the owner, why, a done check, its parents, its state,
      what it waits on, the "now" line, and when it started and closed. Keep one copy, readable from every crew and
      node.
- [x] 2. A step is today's task with a work id. One task may serve several works.
- [x] 3. A step closes only with a handoff: what was done, what was checked, what is left, where the result is. A review
      ends with "ok" or "back", with reasons.
- [x] 4. Code moves the states. The model only judges content.
- [x] 5. A work is done when all its parts and its own steps are done. Its last step hands the result to the owner:
      release, install or send.
- [x] 6. Limits live in code: review rounds and spend per work. Past a limit, the work goes to the owner.
- [x] 7. Check a work when it is filed. Refuse it without a title that says what changes, without a why, or without a
      done check.

## 2. Work page and board (the first thing the owner sees)

- [x] 8. Work page. At the top: the title, why, the done check, the "now" line, and what is needed from the owner. Below
      that: the tree of parts, then every step in order with its start and end, who held it, how long it took, what it
      cost, and its handoff. Last: totals for the whole tree.
- [x] 9. The board shows top-level works. A click opens the page; each level below opens the same way.
- [x] 10. A "needs you" list sits on the board. The owner answers there, and the answer goes back to the waiting step.
- [x] 11. The plain-language explanation is built from the work record, not from a single task.
- [x] 12. Works are read from every node.

## 3. Filing work

- [x] 13. CLI commands to file a work, add a part and add a step.
- [x] 14. A broad request starts with one step: find what is wrong, or make a plan. Its result is the list of works,
      which the owner can trim.
- [x] 15. A work can also start from outside or from a schedule: an incoming letter, a monthly invoice.
- [x] 16. The old way of filing tasks keeps working. A task without a work gets one.
- [~] 17. Dispatch is built into zmina, with rules each crew can set. Remove the duplicate dispatcher seats.
- [x] 18. Update role instructions and skills so roles file work in the new shape.
- [x] 19. Group existing tasks into works, open ones first. Cases the grouping is unsure about go to the owner.

## 4. The owner in the loop

- [x] 20. Nothing goes outside without the owner's yes: send, publish, pay. What went out is recorded: what, to whom,
      when.
- [x] 21. Waiting on outside has a follow-up date. After two reminders with no answer, the work goes to the owner.
- [x] 22. A daily sweep puts stuck works on the board.
- [x] 23. The number of reviewers is decided inside each work (owner, 2026-12-08), not fixed by zmina. Today
      about half of all tasks are reviews.

## 5. Talking with the owner

- [x] 24. A talker role in zmina, outside any crew. It explains and files works, and on the owner's word it changes a
      work (trim, reorder, drop, answer what a work waits on). It never drives a role directly.
- [x] 25. The talker reads the work ledger and is recycled, so its context does not grow.
- [x] 26. A docked window on the board for asking about a work, or about anything.

## 6. Check and ship

- [x] 27. Tests for each piece; the public-repo check stays green.
- [x] 28. Run it end to end on a trial crew with three works: a tool release, a design, an office letter.
- [x] 29. Release when the owner says so: the verify gate, then main, install, servers.
- [x] 30. Move live crews one at a time, with a way back.
- [ ] 31. Check a week later: how many works were filed right, and where pages and explanations are still unclear.

## 7. The day's map (Today view) — concept accepted, details open

- [x] 32. Today beside Board: roles, projects, what came out, lines between them (on main).
- [ ] 33. Details, with the owner: what a project card says (now the last step's first line), what counts as an output
  and which to name first, how many projects and roles, a ninth role's colour, the map on a phone, a project card
  opening its works on the board. Experiments stay on the trial crew until he says.

## 8. Branches and worktrees belong to a work (tear up / tear down)

The owner, 9 Dec: branches and worktrees pile up with no owner. About 20 landings that were rebased onto main and about
30 branches stacked on another task's branch are never collected, and the daily sweep stopped at 43 of 95. This is
work W-40; each item below that is not done is one of its parts.

What the code does today (read 9 Dec):

- A task with its own worktree records `worktree`, `branch`, `base` and `fork` (`internal/task`). Nothing else owns
  a branch: the lead's batches (`next-*`), `ui/*`, worktrees an agent made, branches made by hand are nobody's.
- `task gc` and the daily sweep (`cmd/worktree_gc.go`) remove a closed task's worktree and branch when it is clean
  and `worktree.MergedHead` says merged: the branch head, or a head recorded on the task, is an ancestor of `base`.
  A rebased landing is never an ancestor, so it stays. A stacked branch's `base` is the other task's branch, which
  is gone or never reaches main, so it stays too. The after-merge check (`cmd/after_merge.go`) judges by the same
  ancestry and never sees a rebased merge.
- `task land` records `landed: {into, commit, prev, at}` on a task, and `todo decided --rule accept --branch`
  records a batch's branch, head and base when it is taken into main. No record says that a task's work reached
  main itself.
- `task gc --force` keeps a dropped task's unmerged commits and changes in git first (`worktree.Tree.Preserve`),
  and refuses the removal if they cannot be kept.
- Closing a work (the work beat when every step and part is done, `work done`, `work drop`) touches no git.
- The sweep runs `task gc` under one deadline of one minute for the whole pass; what it did not reach waits a day.

### Tear up

- [ ] 34. A work owns its branches and worktrees. A step that makes a worktree records it on the task, as today; the
      work lists its steps' records and those it adopted, with each one's repository, branch, worktree and what made
      it. `zmina work show` lists them, each with its state: live, landed (where, at which commit, how zmina knows),
      kept (which live branch builds on it), or removed.
- [x] 35. Nothing is ownerless. A branch or worktree made outside a task is adopted by a work: `task land --into
      <batch>` adopts the batch branch for the works of the tasks landed in it; `zmina work adopt W-n --branch
      <name> | --worktree <dir>` adopts one by hand (the lead's `next-*`, `ui/*`, an agent's worktree, a branch
      made by hand). A listing of the crew's repositories names every branch and worktree no work owns, and the daily
      sweep tells the lead of new ones once. The pile there today is adopted in one pass, the unsure ones put to
      the owner as one check, as `work backfill` did for tasks.

### Tear down

- [ ] 36. zmina records where a task's work reached its base, and judges by that record, not by ancestry. The record
      is written once, when zmina sees the landing: the branch head is in the base (a merge or fast-forward), every
      commit of the branch has an equal patch in the base (`git cherry`: a rebase, a branch stacked on another
      task's), or the batch it landed in was taken into main (the accept record's head, and main holding it). A
      landing zmina cannot see (a squash) is recorded by the lander with one command. The task file gets one new
      optional field; an older zmina drops it. The after-merge check reads the same record, so a rebased merge
      starts its window too.
- [x] 37. Closing a work removes its branches and worktrees. When a work closes as done, each branch and worktree it
      owns goes once its landing is recorded and its worktree is clean; one that did not land stays and is named on
      the work page. A branch that another live branch or an open batch builds on stays (that branch's base is it,
      or its tip is in that branch and not in main) and goes when that one is gone. The removal runs outside the
      state lock, like the sweep, one removal under the lock at a time, and each is an event; the work page says
      what went and what stayed and why.
- [ ] 38. Dropping a work keeps its work in git first. Its branches and worktrees that did not land are kept by the
      existing preserve (`zmina-preserve/<id>-<tip8>` and the `refs/zmina-preserve-dirty/` refs), then removed; what
      cannot be kept stays and is named, as `task gc --force` does today.

### Fallback

- [ ] 39. The daily sweep finishes its pass. It stays for tasks filed before works and for a close that was cut off
      (the machine slept, the ticker restarted); it judges by the same landing record as 36. The one-minute deadline
      for the whole pass goes: each git call keeps its own timeout, the pass runs off the beat so the ticker is not
      held, and a pass that overlaps the next beat is found claimed. It reports what it removed and what it kept and
      why; a pass over a pile the size of today's (95) runs to its end.
      The landing look 36 added to the after-merge beat goes the same way: today it reads every done task of the last 14
      days with no record again on each pass, newest first, within 30 seconds; it skips a task whose branch and line have
      not moved since its last look, or goes round in turn, so an old candidate is reached under load too.

Each part is small enough for one review. 36 comes first: 37 and 39 need its record, and 34 shows it. 39's deadline
change needs nothing else and can go in parallel.

## Log

- 2026-12-08: plan rewritten around outcomes; owner decided 23 (reviewers per work) and widened 24.
- 2026-12-08: work record (internal/work), status worked out from steps and parts, `zmina work` commands, `task new --work`, reviews and their verify inherit the work; filing refuses a title that names the doing (1, 2, 7, 13).
- 2026-12-08: a step of a work closes with its handoff; the work beat closes ready works, clears a date that came, follows up an answer from outside (2 reminders, then the owner), puts a work over budget, a review that did not agree and a 3-day stall before the owner; an ask about a work holds it waiting on the owner (3, 4, 21, 22; 5, 6 in part).
- 2026-12-08: a step of a work closes with its handoff; the work beat closes ready works and puts a done card before the owner, clears a date that came, follows up an answer from outside (2 reminders, then the owner), and puts a work over budget, a review that did not agree and a 3-day stall before the owner; a decision about a work holds it waiting on the owner (3–6, 21, 22). The release, install or send itself is the last step's job, under item 20.
- 2026-12-08: the board shows top works as cards (steps and parts folded in), the work page in the panel (why, done check, now, the owner's questions answered there, parts as a tree, steps with times, role, cost and handoff, totals), explanation from the work record, works from every node and a remote work's page read from its node (8–12). Checked on a trial crew in a scratch home; screenshots not possible while the display sleeps, checked through the DOM.
- 2026-12-08: `work new --step <role> --asked` files a work with its first step, `--plan <role>` with a plan step whose parts the owner trims; a role's packet names the work its step is of and that it closes with its handoff; dispatcher and role instructions file works first; `work backfill` groups open tasks into works (unsure ones told to the owner) (14, 15, 18, 19). 16: wrapping every new task in a work broke the old close-with-a-note flow (62 tests), so a task filed with no work stays one and the board shows it as its own card; backfill wraps old ones. 17: dispatch rules exist (routes); removing the duplicate dispatcher seats is a change to live crews, done with item 30.
- 2026-12-08: `work out` records what went outside (what, to whom, when) and is refused without the owner's own yes to an ask about the work, one yes per thing; roles are told so in the packet and the reminder step (20). A work says how its steps are reviewed (`--review off|1-5`), never more than the crew file's (23). Full suite green but for two old macOS temp-path tests.
- 2026-12-08: the talker: an "Ask" window on the board; each message is a fresh model run with the works, what waits on the owner, the open work's page and the last 8 lines of the talk (no context of its own); it answers and names actions from a short list (file, change, part, drop a work, answer an ask) that zmina runs as `talker`; never a line to a role, never the owner's yes to go outside (24–26). Schema checked against the real model once.
- 2026-12-08: end-to-end test of three works on a trial crew, roles played through the CLI: a tool release made of two parts, a design that starts with a plan the owner trims, an office letter sent on the owner's yes and followed up after its date (28). It showed two fixes: a part that is ready counts as done for its parent in the same sweep, and a work closes on a step of its own (its parts done alone leave it saying its last step is to come). Tests for every piece, the full suite and the public check green (27).
- Left: 29 (release) waits for the owner's word; 30 and 31 follow it; 17's removal of duplicate dispatcher seats goes with 30.
- 2026-12-08: the owner asked to drop the old way: every new task is now a work of its own (none given, none inherited, not `--work -`, not loop work or a review), so every step closes with its handoff. The tests' roles now save one before they close; the dispatcher hears of a close by its result.
- 2026-12-08: released on the owner's word, with the lead's go: rebased on main, server verify green, main fast-forwarded, installed; the seats were told the step close rule. Tasks opened before stay as they were (29).
- 2026-12-08: 30 started on the owner's yes, with the lead's go: the home crew is on works (27 works hold its active tasks, the in-flight ones too; 13 unsure groupings went to the owner as one check, which the lead settled). Way back: the tasks copy in the crew's rollback folder; restore it and remove works/. The second home crew had nothing to move. Next: the client crews on the server, one at a time.
- 2026-12-08: 30, the first client crews on the owner's yes: their laptop copies are moved (one task became a work, a tasks copy kept for the way back). Their server copies wait for the lead to roll the new binary there (the old one has no `work`). 17: those laptop dispatchers are not duplicates: they serve seats that run on the laptop (the owner's office seat among them).
- 2026-12-08: 17 back to partial: keeping those laptop dispatchers is my finding, not the owner's decision yet. The owner chose the way: dispatch built into zmina, the dispatcher seat asleep until zmina has something it cannot handle; `sleep_idle_minutes` on the dispatcher's entry makes it so.
- 2026-12-08: the owner keeps one client crew on the old zmina for now: its server is not rolled and its tasks are not moved (its laptop copy is stopped). Item 30 covers the others.
- 2026-12-08: the first client crews' server copies moved on the owner's own word (that server only): the new binary rolled with a full copy for the way back, the tasks put into works (13 and 11), the change recorded in the operator's changelog. Left for 30: the last client crew, when the owner says; the crew kept on the old zmina stays so.
- 2026-12-08: the last client crew to move, moved on the owner's word: server binary rolled with a full copy, 55 works hold its tasks. Item 30 is done for every crew but the one the owner keeps on the old zmina while a client depends on it.
- 2026-12-08: 31 is set as a reminder to the owner on 15 Dec, 09:00.
- 2026-12-09: item 8 planned (W-40): branches and worktrees belong to a work; a landing record that survives rebase and stacking; a work's close removes what it owns, a dropped one preserved first; the daily sweep stays as a fallback and finishes its pass (34-39).
- 2026-12-09: 37: a work closed as done removes its steps' branches and worktrees, judged by the landing record (one seen at the close is recorded then); what stays (not landed, changes, a step open, a live branch or open batch on it) is named on `work show` and the work's page, and looked at again hourly for 14 days after the close.
- 2026-12-09: 35: a work owns the branches and worktrees made outside its steps (`adopted` in its file, `owns` in `work show`); `task land --into` adopts the batch branch for the task's works, `work adopt` one by hand, `work ownerless` lists the rest with where each stands and `--adopt` places them (unsure ones kept by one work, the owner asked once); the daily sweep tells the dispatcher of new ones once.
