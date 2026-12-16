## Sim — the shift under faults

`zmina sys sim run` runs zmina's own commands in its process against a made-up machine and breaks it on purpose, to find
what a reviewer finds only with a test written for one path: a look that told less than it seemed taken as a fact, and
a line, a debt or a task lost on it. No model, no tmux, no claude, no network, and no real crew: the crew is a copy
under `$TMPDIR/zmina-sim/seed-<n>`, and `HOME` is that directory for the run. A crew that never calls it changes nothing.

The built-in crew is a dispatcher; a `dev` of three instances whose conversations fill fast (`context_max: 60k`), so the
ticker compacts them often; a `designer` with low `restart_at`, `restart_idle` and `restart_done`, so the ticker restarts
it fresh from its note; and a `reviewer` the crew file calls of the other model family (`model: gpt-5`; the machine plays
it as any seat). Its routes give a continuation to the seat that held the task, design work to the designer, a review to
the reviewer and the rest to a pool by limits, with `busy: copy-or-pool`, and `auto_review: on`. `--crew-file` takes of a
crew file what a made-up machine can run: `dispatcher`, `routes`, `busy`, `auto_review` and the context and restart keys,
and of each role `context_max`, `context_action`, the restart keys, `keep` and `instances`, with its model family (a Codex
role is played as any seat, of the Codex family). Never a program, a node, a plugin, a watch or a schedule. The keys are
what the YAML means (anchors, aliases and `<<` merge keys resolved; a role declared with nothing is an empty role), the
file is only read (no history or notice beside it), and its warnings are printed.

The machine: tmux panes and Claude sessions whose made-up seats take lines a turn at a time, accept the tasks handed to
them (`task accept`), work each for a few turns, waiting between them as for a build, close it (`task done`; a review
with `--verdict`, a reject one time in three) and ack what asks for an ack. A few seconds after a start, a `/clear` and
a compaction each session runs its session-start hook (`zmina pending --brief`), which tells it its start's tag. Each turn spends some of the plan's five-hour
window, which a status line shows the limits tap. A conversation zmina compacted ends that turn idle; only a line starts
the next. The ticker beats every simulated minute (`RunTick`, as `zmina sys tick`, with the limits as the tick reads them).
Tasks arrive by the owner's hand (`task new`, a third with `--worktree` of a git repository whose commits have a fixed
date) and, when the crew has routes, half by them (`task new --route`: `--kind design`, `--after` an earlier task, or plain
work); a seat or copy they pick that is down is started with the `up` zmina names, and the dispatcher starts the seats the
ticker tells it to. A seeded schedule makes faults:

| Fault | What happens |
|---|---|
| `ticker-dies` | the beat dies at one of its marks: what it wrote before (a flush) stays, nothing after (the files are put back as a killed process leaves them), the lock is let go |
| `task-unreadable`, `task-half-written` | a task file (an active task's, three times in four) mode 000 or cut short, for 1 to 15 minutes, then put back unless zmina wrote it anew meanwhile |
| `state-half-written` | `state.json` cut short, the same way |
| `seat-dies` | a seat's process ends mid-turn |
| `look-tells-nothing` | for one role, tmux, the registry or the transcript does not answer for a few minutes |
| `clock-jump` | the machine sleeps 1 to 12 hours: nothing runs, then everything goes on with the clock moved |
| `line-crossing` | the dispatcher and a seat write each other on one task at once |
| `plan-limit` | the five-hour window jumps to 88–100%, resetting in 20 minutes to 4 hours: the ticker warns, asks for checkpoints and holds the plan's roles |

After every step it checks six invariants against the world's own truth (the task files as they are without the
faults, a file a writer replaced or removed meanwhile as it is now, the processes up, the conversations and their
turns), never against what zmina read:

1. **No queued line is lost**: every line that left a role's queue (inbox or failed list) is accounted for, one by
   one: delivered to it (one of a post's lines whole, behind only its number and crossing mark, or the pointer to its
   whole text when it was too long), taken out with an event that names it (`dropped`, `acked-queued`) or counts it among lines of
   its kind (`go-on-retired`, `task-packet-pruned`), its delivery card closed as dropped or failed with why (a
   checkpoint request dropped when the plan is held), or a task packet replaced by a newer one of its task. A role whose
   state is gone took its queue with it only when the shift archived it (`pruned`).
2. **None is typed twice**: an ack id reaches one conversation once, whichever post carries it (said again as
   `still pending since`, or to a new conversation, is allowed); the go-on line is delivered once for each time it was queued.
3. **No open task is left with no holder**: an active task names a role of the crew.
4. **A continuation owed is paid or still owed**: a go-on debt or queued go-on line ends delivered, or on what the
   world establishes (the role down or going down, another conversation, a turn ended since, none of its tasks open on
   the role); the tracking of a go-on delivered ends with the dispatcher told (`stalled`) or on the same facts.
5. **The state never goes back**: `ack_seq` and `last_tick` never decrease, an ack let go never waits again, a closed
   task does not open by itself (a review's reject reopens it with `review-reopened`).
6. **One conversation runs in one place**: no two processes run one conversation (two claudes on one transcript write
   it in turn, and a line for it reaches either).

| Command | Does |
|---|---|
| `zmina sys sim run [--seed n] [--seeds k] [--steps 300] [--faults all\|none\|<kind>,…] [--crew-file <file>]` | `k` seeds from `n` (default: a random seed, printed). Each prints `seed 5: 300 steps, every invariant held`, or the invariant broken, at which step, the faults in force then, the steps before it (`--last 30`) with every line delivered in them, the command that replays it (`zmina sys sim run --seed 4 --steps 43`) and the crew's files, kept for a look. Exit 1 when any seed broke one. |
| `zmina sys sim run --duration 72h` | check invariants through the first step at or beyond the requested simulated span with the selected faults. The step ceiling is one million unless --steps is set explicitly. Reaching it early is an error. |
| `… --replay-check` | runs each seed twice and says at which step the second run left a file different. |
| `… --trace <file>` | every step as a JSON line: kind, role, detail, output, error, the lines delivered, the hash of the crew's files. |
| `… --keep` | keeps the crew's directory of a seed that held too (with `--replay-check`, the replay's, in the same place). |
| `zmina sys sim profile [--since 14d] [--json]` | what this crew's history says of each role's work (rate and kind of tasks, turn length and size, review rejects, the owner's answer time): the seats a what-if runs. Read-only, no model. Work in progress. |
| `zmina sys sim whatif [--crew-file <file>] [--vs <file>] [--profile <file>] [--since 14d] [--days 7] [--runs 10] [--seed 1] [--parallel n] [--json]` | runs a crew file, and a second one with `--vs`, against that profile on the made-up machine, no fault and no model: `--runs` seeds, `--parallel` at once (a process each, default half the CPUs), and prints each file's mean and spread of tasks done, waits, restarts, tokens and plan. Work in progress. |

**Replays exactly.** Every choice comes from one seeded generator and the made-up clock, the commands run one at a time,
and the run's directory is the same for a seed (what zmina writes names its paths; a task packet's id is the hash of its
text): a seed is the whole input, and each step's files hash the same on a replay. What the shift draws at random
(a start's tag, a rotation's id) comes from the seed (`Shift.Random`); syncs are skipped (`fsx.NoSync`: the files are
thrown away, and a killed process is no power loss); git runs with a fixed identity and date, so a commit's id is the
same. The crew file's history is named by the wall clock and left out of the hash.

**Tests and the long search.** `go test ./cmd -run TestSim` runs a few fixed seeds under every fault, and one replay;
`make sim` (`SEED`, `SEEDS`) runs the long search, 30 seeds of 400 steps from seed 213, outside `make test`. A seed of
about 300 steps takes some seconds: a beat writes the crew's files as the ticker does. That range holds every invariant;
seeds outside it break on defects of the shift the sim found and that are not fixed yet, among them a reopened task's
conversation resumed in a second copy while the first runs it (one conversation runs in one place).

**The fast gate and the slow tests.** `make test-fast`, so `make verify`, leaves out the slow tests: those under the build
tag `slow` (`//go:build slow`), which run a real program outside the repository (the Codex CLI, go, a second zmina), end
process groups or wait on real time, so a loaded machine moves what they wait for. `make test` (race detector, as CI runs it)
runs them with the rest, and `make test-slow` runs only them, under the same test turn. A new test of that kind goes behind
the tag; `go vet` and the linter read the tag too.

Four events record what otherwise left no line a count of the shifts could read:

- `panic`: a zmina command panicked — `<command>: <value> · at <file>:<line> <function>` (the value on one line, at most
  300 characters; the file's base name; never the stack, which stays on stderr). The command then panics as before (its
  stack on stderr, exit 2); a hook that must end quietly (`_turn-end`, `_permission-request` and the other hooks, the
  status-line tap, the read guard) recovers it as before and still records it. By `ticker` for `zmina tick`, else the
  role or `hand`; the role is `$ZMINA_ROLE`. Nothing is recorded when the crew's directory is not there.
- `state-unsaved`: a save or flush of `state.json` failed — `<command>: <why>`, crew-wide. Logged only when the log
  itself can be written (a full disk loses both).
- `task-paced`, `task-unpaced`: a task made (or sent back) waiting for its plan's pace, with why; one let go again (Limits: Class).
- `task-reopened`: a closed task made active again, whoever did it (`task set open`, a review's reject, the merge loop) —
  `done -> open` (the state it had, the state now). `review-reopened` and `loop-reopened` still say why.
- `crossed`: a line delivered with a crossing mark (The crossing mark) — `<kind> with <card id>`, with the line's task;
  once per line (its card keeps the mark only a week).

