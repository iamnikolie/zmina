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

`zmina flow [--since 7d] [--json]` reports landings, failed gates and repeat reviews per day in the crew's time zone.
The window starts at midnight on the day `--since` ago and includes today. The command uses only the event log and
its rotated files, including seven days before the window for earlier steps. `zmina ls` carries today's line as
`flow today: …` when at least one task landed today.

A task **lands** once, on its first `loop-merged` or `reached` event. For `reached`, the timestamp records when the
ticker confirmed integration. The merge itself can be earlier. More than three `reached` entries in one minute count
as a backfill and are skipped. The task contributes to the day of its landing.

- **Lead** runs from task creation (the `task` event marked `new`) to confirmed integration, including queue time.
- **Work** runs from the first `accepted` to the first `result` after that acceptance.
- **Result to close** runs from that result to the author's last `done` before landing. This includes checks, fixes and
  waiting between rounds. A task missing an acceptance uses its first recorded result for this interval alone.
  Later results and reopens keep the original start.
- **Wait** runs from that last close to integration.

Each duration is a median of individual intervals with both ends recorded in order. Daily medians need not add up.
Lead and wait also show the nearest-rank 90th percentile. A dash means no sample for work or wait. Lead and result
to close appear when measured, with coverage such as `[3/5]` when only three of five landed tasks qualified.

**Red gates** counts `loop-gate` events, including conflicts. **Repeat reviews** counts each automatic review filed
in round two or later on its filing day, even for a task still open. A reviewer's send-back (`review-reopened`)
counts as `reject`. A merge send-back (`loop-reopened`) with its gate counts as `red_gate` or `conflict`. A verdict
alone proves no send-back. A manual reopen or missing evidence counts as `other`. A day with only gates or reviews
has zero landings. An empty window prints `no task landed since <day>`.

`--json` returns a list of days. Each keeps `date`, `landed`, `work_n`, `work_median_s`, `wait_n`, `wait_median_s`,
`wait_p90_s`, `red_gates` and adds `lead_n`, `lead_median_s`, `lead_p90_s`, `result_to_close_n`,
`result_to_close_median_s`. Durations are seconds and each `_n` counts measured tasks. When present,
`repeat_reviews` lists the original `task`, the `review` task, `round` and `cause` for each repeat.
