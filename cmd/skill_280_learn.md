## Learn — zmina counts its own shifts

Lessons teach the roles; learn is zmina looking at itself. Once a day, with no model and no network, it counts what
the crews' event logs show of zmina going wrong, per crew and role, and keeps sixteen weeks of it, so a signal that
rose is seen against its own past. Off by default.

| Signal | Counted from |
|---|---|
| `panic` | `panic` (any one is a rise: no base) |
| `state-unsaved` | `state-unsaved` (any one is a rise) |
| `review-reject-again` | `review-verdict` `reject, round N` with N of 2 or more (judged per review when the reviews moved) |
| `task-reopened` | `task-reopened` from `done` (per task closed) |
| `after-merge-failed` | `after-merge-failed` (not `after-merge-env`: the environment is no failure; per task closed) |
| `stuck` | `stuck` |
| `renoted` | `renoted` (a line said again, not acked) |
| `crossed` | `crossed` |
| `requeued` | `requeued` |
| `asked` | `asked`, not an edit (`A-n edited: …`) |
| `lapsed` | `lapsed` |
| `ask-over-budget` | `ask-over-budget` (a question refused past its role's `ask_budget`; Ask budget) |
| `watch-paused` | `watch-paused` |
| `loop-gate` | `loop-gate` |

Beside them two denominators: `tasks-done` (`task` events `done`) and `reviews` (`review-verdict`). The daily count
reads only event fields. The optional retrospective also examines structured ledgers, as described below.

**A rise.** A signal is one series over every crew together (zmina is one, a change to it is one for all); crews and
roles are where the evidence is, not alarms of their own. On the day judged (yesterday): `x` is the last 7 days, `m` the
mean week of the 4 before (0.5 at least). A rise is `x ≥ 3` and `x ≥ ⌈m + 2.5·√m⌉`, with an event in the last 3 days.
`panic` and `state-unsaved` rise at one. A history under 3 weeks is young: 5 in a week is a rise. A signal with a
denominator is judged per unit when the work moved more than twofold against a base of at least 5. A rise once
reported (the weekly pass) stays quiet until its count passes the one it was reported at.

| Command | Does |
|---|---|
| `zmina learn counts [--weeks 4] [--all] [--json]` | the table: a signal a line, week by week up to yesterday (`TO 11-29` is the 7 days to 29 Nov; `-` a week no day of which was counted), its base, the count that is a rise, `ROSE` / `reported` / `cooled` (over the need, but nothing in the last 3 days); the denominators; the crews counted; one `rose:` line per rise with its crews and roles. Every crew of this user on this node, learn on or not (it is a read of their logs); the history's days where it has them. `--all` adds every mesh peer's crews (`<node>/<crew>`): a peer answers `learn counts --cells` with numbers only, no detail, and needs no key. |

The crew file: `learn: on` (the daily count), or a block — `weekly` (on: the weekly pass from this
crew, below), `at` (HH:MM, Monday, default 07:00), `model` (default opus), `week_budget` (dollars a week, default 4), `peers`
(on: the weekly pass asks the mesh's nodes for their counts), `repo` (a checkout of zmina's source the pass may read),
`enabled: false` (keep the block, off). One crew of a node carries it: the first, in the cockpit's order (`crew.yaml`,
then `~/.zmina/<name>/crew.yaml` by name), whose file turns it on; another with it on counts nothing. Another Linux
user's crews are never read; they are counted only as a mesh node, by their own zmina.

The count: the carrier's beat, once a day after midnight on its clock, adds to `learn/counts.jsonl` (next to its crew
file) one row per crew and day up to yesterday — `{day, crew, version, counts: {signal: {role: n}}, den: {…}}` —
from the day after the last one it holds, the first time as far back as a log goes (16 weeks at most; a log's first
day is skipped, as its rotation likely cut it). A day is counted once; yesterday's row carries the zmina that counted
it, an older one none. A crew whose clock is behind the carrier's is counted up to its own yesterday: its day still
running is left to the next beat. Event `learn-counted` (`<n> crew-days up to <day>`), `learn-failed` on an error; `learn/state.json`
keeps the day counted and the counts each rise was reported at.

**The weekly pass** (`weekly: on`, needs `repo`). On Monday after `at` (or the first beat of a week that had none),
only when something rose and the week's budget is not spent, the beat starts `zmina learn pass` in a process of its own
(none while the Claude plan is held). One pass at a time: a pass, scheduled or by hand, refuses while another runs
(`a pass is going since 07:02`), and the budget it is given is held in `learn/state.json` until it comes back; one that
never does (an hour later) is counted at that budget. The spend is kept in `learn/state.json` too, a total per week
keyed by its Monday (`weeks`, the last 104): a pass, as it starts, raises its week's total to the log's `learn-cost`
lines when they hold more (a cost an older zmina wrote to the log only is kept from then on), saves it with its hold,
and is given the budget less that total; its cost is added when it ends. A week's total only rises: a log rotated, cut
or lost gives nothing back, and a clock that steps into another week and back finds the week as it left it. An older
state's one `week`/`spent` reads into its week and is not written again. A cost the log does not take stays held there and is
written before the next pass starts; one that cannot be written, a week's spend that does not read, or a state that
does not read (the beat leaves it as it is, `zmina doctor` names it) starts no pass. One
question at a time: while the last pass's question waits on the owner (or its pick on its task), no pass starts. One model run, as the lessons triage's seat: `claude -p` under the crew's
namespace, `--restricted --tools Read,Grep,Glob --permission-mode dontAsk`, no MCP, no session, `--max-budget-usd` the
week's budget left, its answer held to a schema; its working directory a worktree of `repo` on `main`, detached, removed
when it ends. It is given the risen signals with 8 weeks of counts, the rest for context, up to 20 events of each risen
signal from this node's crews (day, crew, role, task, the detail cut to 300 characters; an event whose detail, role or
task the lessons' scanner refuses, `lessons.deny` of its crew included, is dropped whole; other nodes give numbers
only), what the tasks they fell on cost (this node's transcripts), and the candidates offered before and how they were
answered. It answers at most three candidates (none is an answer): signal, title, evidence, cause, the smallest change
(file, function), a forecast the counter can check, the risk. One that names a signal that did not rise or leaves a
part out is dropped. zmina writes one revision of the document `zmina-learn` in the carrier's docs (`## What rose`,
`## C-1 · …`, `## Note`, `## Checked`) and, with candidates, one question on the owner's list: a look, options
`C-1: <title>` … and `nothing`, recommendation `nothing`, so a question left to lapse starts nothing. The rises
reported sleep (above). The pass makes no task, pushes nothing, edits no file. Its cost is event `learn-cost`
(`$0.84`), a line `zmina learn $…` in `zmina usage`; event `learn-pass` says what it did (`nothing rose …: no model
run`, `2 rose, 1 candidates: zmina-learn revision 5, asked A-4`), `learn-failed` why it failed.

**A pick.** The beat reads the question once it is closed: an answer naming a candidate (`C-2`, `c2`, `C-2: …`) makes
it a task for the seat the routes give project `zmina` (`--route --project zmina`, by `zmina`), titled `zmina learn:
<title>`, its text the candidate whole, in a worktree of `repo` from `main` (its branch is what the verdict follows); with no routes, or none that answers, the dispatcher is told the candidate
instead. Any other answer, or a lapse, makes none. Event `learn-picked` (`A-4: C-2, task T-1`, `A-4: nothing`). A pick
whose task cannot be made, nor the dispatcher told, keeps the question open and is tried again on the next beat
(`learn-failed` once); a task an earlier try made is found by its text, not made twice, after a crash too (where to look
is saved before the first try). A task found dropped (its worktree was not made) is not the pick's: the question stays
open and another is made, at once after the first such, a day after the last one after that. Every candidate offered is kept
with how it was answered and, once measured, its verdict, for the next passes.

**The verdict**, by the counter, no model. A pick is frozen with its signal's base on this node (the mean week of the
four before the rise, not the week of the rise) and the crews it was counted over. Once its task is done and its head
is in its base, that commit is frozen too, and the window starts the day after the first count whose zmina (the
version on the row, `v0.1.0-4-g1a2b3c4`) holds it; a task opened again starts over. The window is 2 weeks, or as
many as the old rate needs for 8 events, 8 at most. `helped`: the count in it the old rate would give at most 5% of the
time (Poisson); `did not help`: the count at the old rate or above; `unclear`: between, or a day of the window missing
for a crew of the base, or counted by a zmina without the commit (rolled back) or not known to have it (a day counted
later carries no version) — a day not counted is never a day with none; `returned`: it helped and has risen again since. Event `learn-verdict`; the next revision lists them under `## Checked`.

| Command | Does |
|---|---|
| `zmina learn pass [--dry-run]` | run the week's pass now (the ticker does it on Mondays); only on the carrier with `weekly: on`. `--dry-run` prints what the model would be given and runs nothing, learn on or off. |

`zmina doctor` for a crew with `weekly: on`: `repo` a git checkout, `claude` on PATH, the last pass or why it failed.

