## After merge — a check the ticker runs once the work is in

A merged change is not a change that held. The author of a task with a branch of its own (`task new … --worktree`) can leave a
check that measures the effect (an `oolog` count of the error it fixed, a `curl`, a metric) for the ticker to run a while after the
merge: `zmina task after-merge T-4 "<command>" [--window 24h] [--deploy <name>] [--timeout 2m] [--env-rc <3-255>]`, usually beside the
result. The task's role, the dispatcher or the owner sets it (not a zmina a check started); the role's session is held to the task's
hand-out as a close is (an earlier session or another copy: exit 5, unchanged; `--handoff`); `--clear` takes it away; setting it
again keeps a merge already found. `--window` is a span (`90m`, `24h`, `2d`; default 24h, at most 30d, `0s` at once).

- **The merge.** Every 5 minutes (sooner when a check is due) the beat, with no lock, reads the ledger for checks still to run and
  takes the task's landing as recorded (`reached`, see Where the work reached main), else looks for it in git as that look does and
  records what it saw: a rebased merge, a branch stacked on another task's and a batch taken in start the window as a merge does.
  The head is kept on the task from when the check is set (with the commit its done check ran at), so a branch deleted after the
  merge is still known as merged; `task gc` leaves the branch of a check that has not yet seen its merge. A dropped task's check
  ends unrun.
- **A named deploy.** With `--deploy web` the window starts at the first `zmina task deployed web` marked once the branch is merged, not
  at the merge: the mark looks in git itself, so a merge the beat has not yet seen is in it. `zmina task deployed <name>` (old name `zmina deployed`, which runs it) is a deploy script's word that the deploy is out (a name of letters, digits, `.`, `-`, `_`); the
  marks are kept in `deploys.json` (the last 20 of each name) and logged as `deployed`. A task file that does not read is named
  (`not read, so their checks after merge are not in this deploy: task T-5.json`, exit 0: the deploy is marked), and the beat's
  pass names it once in its lines (`after merge: not read, their checks not looked at: …`).
- **The run.** Once the window has passed, the beat runs the command with `/bin/sh -c` in the task's repository (its checkout, not
  the worktree, which may be gone), with the environment a done check has (secrets scrubbed, `ZMINA_IN_CHECK` set), for `--timeout`
  (default 2m, at most 5m), three checks a beat at most. It runs once: a pass holds `after-merge.lock` until it has recorded, so
  an overlapping beat runs none of its checks. A signal to the ticker kills the check's process group, keeps the run unrecorded (the
  next beat runs it) and then ends the ticker.
- **What comes of it.** Exit 0: `after-merge-passed`, nothing more. A failure (an exit status, a timeout) makes a new task for the
  same role (the copy's base: `dev`, for `dev#2`), in the same repository with a worktree of its own when the first had one, titled
  `Check after merge of T-4 failed: …`, asking why the change did not hold, with the command, the failure and the end of its output;
  it is handed out and started as the later sweep's task is. The old task records it (`follow_up`), the new one its origin
  (`after_merge_of`), and `task show` says both; event `after-merge-failed`. A check that could not run (exit 126 or 127, its
  `--env-rc`) judged nothing: a note to the dispatcher, no task (`after-merge-env`).
- **Where it shows.** `zmina task after-merge T-4` and `task show T-4`: `after merge, 1d after the merge: <command> · waits for the
  merge · set by <who>`, then `due 28 Nov 14:00`, `passed …`, or `failed: exit 1, T-9`. The task's JSON carries it as `after_merge`
  (who set it in `by`). One the task's own role set is the author's exam of its own work: it runs all the same, `set by the author
  (dev): self-set`, and its pass reads `passed 28 Nov 14:00 (self-set: the author's own check, not verified)`; its
  `after-merge-passed` event and the beat's line end in `(self-set by dev)`.

