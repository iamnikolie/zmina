## Where the work reached main

A task with a branch of its own records where its work reached its line: `reached: {into, commit, head, how, batch, ask,
by, at}` in its file (optional; an older zmina drops it), and `task show` says it (`reached: main 1234567 by patch, head 89abcde at
2026-12-09 10:00, recorded by ticker`). The line is the task's base, or, when the base is another task's branch in the same
repository (a branch stacked on it), that task's line, through up to 8 of them: a stacked branch's line is main. `into` is the
line, `commit` the line's commit read when the work was seen there (it holds it), `head` the task's head that reached it. `how`:

- `batch`: the task landed into an integration branch (`landed`), the newest accept item about that branch (`todo decided --rule
  accept --branch`) that holds its landing (its snapshot lists the task at the landing's commit, or with none stored the item's
  head holds that commit) has its head in the line, judged as below from the item's base; an older item is never judged in its
  place. `batch` and `ask` name them, `head` is the task's own. Judged first; a branch that went on past its landing is judged by
  its own head instead.
- `merge`: the branch's head (when the branch is gone, a head known of it: the one the check after merge saw, the landing's, the
  merge loop's, the one its done check ran at) is in the line, a merge or a fast-forward.
- `patch`: every commit of the task's own (the fork to the head, merges left out) has a commit of equal patch in the line (`git
  cherry`): a rebase, a cherry-pick, a stacked branch taken in with the one under it. A landing of only some of them is not one.
- `hand`: `zmina task reached T-4 <commit> [--into <branch>]`, for what git cannot show (a squash): the commit must be in the
  line. Refused, nothing written: a commit the line does not hold, no such line, no repository, a record already, a caller not
  the task's role, its filer, the dispatcher or the owner. Prints `T-4 reached: main 1234567 by hand, head 89abcde`.

A head that is the task's fork has nothing of its own and is never judged. The ticker looks with the checks after merge, with no
lock, at done tasks with a branch and no record closed in the last 14 days, newest first, within 30 seconds of git a pass, and
records what it saw under the lock (event `reached`); what git cannot read now is looked at on the next pass, and said nowhere. A
check after merge looks for its own task's landing whatever its state. The merge loop records its merge (`by merge`, recorded by
`loop`) on a task with no record.

A record says where the work it saw went, not work done since. A task reopened (a closed task made open or waiting) loses its
record and is looked for anew. The check after merge (the beat and `zmina task deployed`) counts a record only while it covers the
branch: the branch is gone, or its head is the record's head or one before it; else it looks again, waits while the new work is not
in, and writes the landing it then sees over the old record. Nothing else writes over a record: the ticker's look takes only tasks
with none, and `zmina task reached` is refused while one is there.

### Flow — how long work waited

`zmina flow [--since 7d] [--json]` prints a line for each day, from the start of the day `--since` ago (the crew's zone, default 7d) to today, of the
tasks whose work reached main that day, with no model and from `events.jsonl` and its rotated files alone: `2026-12-09  28 landed · work 22m ·
wait 44m (p90 3h21m) · 9 red gates`. A task **lands** on its first `loop-merged` or `reached` event, and it is counted on that event's day: for
`reached` that is when the ticker saw the work in the line, not when git merged it (a first run of the look that catches up on the tasks closed in
the last 14 days records them all at once, and that day reads long). **Work** is the time from the first `accepted` to the first `result` after it; **wait** is from the author's last
close (a `task` event `done`, with or without a note) before the landing to the landing: how long finished work sat before it reached main. A task
missing one end is counted as landed and measured by the other alone; `work -` and `wait -` say none could be. The figures are medians; `p90` is the
nearest-rank 90th percentile of the waits. `red gates` is the day's `loop-gate` events (a red gate or a conflict of the merge loop, Loop), also on a day
nothing landed (`0 landed · 2 red gates`); none, and the part is left out. Nothing landed in the window: `no task landed since <day>`.
`--json` is a list of `{date, landed, work_n, work_median_s, wait_n, wait_median_s, wait_p90_s, red_gates}` (seconds; `_n` is how many tasks each
figure is of). The log is read from 7 days before the window, for the start of a task that landed in it. `zmina ls` carries today's line as
`flow today: …` and says nothing on a day nothing landed. The sums are `internal/flow`, a pure function of the events, the window and the zone.

