## Notes — signals for the dispatcher

For a job outside the crew (a launchd or systemd watcher, a script) that has found work: it signals, the
dispatcher routes the work to a seat. No headless `claude` of its own.

`zmina [--config <crew>] send dispatcher --when-idle --signal [--from <source>] [--if-up] <text>` (old name `zmina note
[--from <source>] [--if-up] <text>`, same output and exit codes; `--from` or `--if-up` alone makes it a signal too)
queues `<source>: <text>` for the dispatcher, whatever its key (a role of this crew called `dispatcher` that is not the
dispatcher keeps its name for a plain line, never for a signal or a report; `--signal`, `--if-up` and `--from` go with
`--when-idle` and without `--task`). Without
them — a role's or the owner's plain `zmina send dispatcher --when-idle <text>`, the Telegram plugin's words among
them — it is a line to the dispatcher's key as for any role: one line, an S-id, said again until it is acked, an
identical one a line of its own (`--task` or no `--when-idle`: the same) (`--from` defaults to `$ZMINA_ROLE`, else `hand`; whitespace and newlines fold to one
line; control characters are dropped — every line zmina types goes without them, since a control byte typed into a
pane is a key). A text over 1000 characters is never cut: its whole text goes to the crew's inbox and the note is its
head and `… (+N chars, full: zmina lines show in-<id>)`. Notes from `zmina send dispatcher --when-idle --signal` and the watches are **signals**: a queue of their own, refused at
intake when 20 wait and never dropped once accepted; the note of the owner's answer (`zmina todo`) is taken past that, since
his answer is written before it. The ticker's health notes are a second queue,
deduplicated and capped at 20 on their own. Once the dispatcher is booted (below) and idle,
with nothing typed in its input line (a dim suggestion of Claude Code's counts as empty; a draft
holds the queue until it is sent or cleared), everything waiting goes as one line, signals first —
`[zmina] mr-watch: !35 — 4 new threads (reviewer X) · dev: ended`. A note still waiting with the
same source and text is not queued twice; once told, the same note is news again. Event `noted`
in the log.

Exit codes: `0` queued (or already waiting), `1` error (no crew file, 20 signals already wait),
`3` with `--if-up`: the dispatcher is not up, nothing queued — the caller falls back to its own way.
To look first: `zmina --config <crew> ls --json`, the dispatcher's `state` is `up`.

Identical consecutive ticker output is folded across commands: the first line prints whole, then repeat totals at powers of two and the final total before a different line. `tick-lines.json` beside the crew file keeps only the current run. Unknown crew-file keys warn once per file content version, across commands (`noise/crew-warnings/`); `doctor` and strict validation still show them. The daily worktree sweep reports a moved or missing repository once per path (`noise/moved-repositories/`), not again every day; a manual `task gc` still lists it.

Safe from launchd and systemd: no TTY needed, the state lock is the one every command takes, and tmux is found
in `/opt/homebrew/bin` or `/usr/local/bin` when PATH is `/usr/bin:/bin`. Pass the crew explicitly
(`--config ops`): such a job has no `$ZMINA_CREW`.

### The dispatcher pass

`runtime: pass` (the dispatcher's entry only; any other role is refused) puts zmina's own bridge in the dispatcher's
seat instead of a Claude session. It takes what the shift posts to the dispatcher (signals, notes, its queue, by the
same delivery, batch window and acks) from its file inbox, and answers each batch with one fresh `claude -p` run
(`model:`, sonnet by default) that remembers nothing of the last: the crew is read anew for it (`zmina ls`, `zmina
task ls`, `zmina peek` of the roles the batch names). The run returns actions, which the pass does through zmina's
commands as the dispatcher: `tell` (`send --when-idle`), `restart`, `reassign` (`task set --role`), `task` (`task new
--route`, or a role the request names), `owner` (`todo add`, with 2 to 4 options, the recommended one among them, and `--decide` when an answer cannot be taken
back; one without options is refused before a question of the day is spent), `none`. The batch's ids are acked once done; a run
with no answer, a crew that could not be read, or steps that all broke on their command ack nothing, so the lines are
said again (renotify).

The pass is the one zmina process that lives across an install (a beat of the ticker is a new process each time, the
courier starts again by itself). So between batches it looks whether the zmina on disk is still the program it started
from, and once a new one has stood unchanged for 20 seconds it goes on as that one, in the same pane and under the
same pid; the crew's log has `pass-renew`. Before this a pass kept reading the crew file as the zmina of the day it
started did, and refused a file with a key added since. A new zmina that cannot be started is said once (`pass-renew`
with the error) and the pass serves on as it was: `zmina restart <dispatcher>` starts it anew.

The ladder is code's, kept in `state/pass/rungs.json`: about one role in 4h (`dispatch: limits: window`), at most two
nudges (`nudges`), then one restart
after a nudge, then one hand-over after a restart, past that only the owner; one step about a role a batch; at
most 4 questions to the owner a day (`owner_questions`). A task the dispatcher itself holds is handed on without the
ladder. A step the ladder does not allow is refused and shown on the seat's screen.
`budget:` on the entry is what the runs may cost a day ($10 when none; one run at most $0.30), kept in
`state/pass/spend.json`; past it nothing is acked, and the owner's todo hears once a day that the lines wait. A run
that printed nothing (no login, no network) costs nothing. Each run's
cost is logged (`pass-cost`) and `zmina usage` shows `Dispatcher pass $x: <crew> $y (n times)`. The last run's
account is the seat's status line (`now` in `zmina ls`), from when that run ended. A batch of FYI lines alone has no run. A pass
takes `model`, `budget` and `keep`; Claude's, Codex's and Antigravity's keys, `args` and `delivery: tmux` are refused. No context
grows, so nothing is compacted or restarted for it.

A pass takes no task because it has no session to accept a handoff. The crew file rejects a pass as the target of a
`schedule`, `later_sweep`, a `project`, `kind`, `review` or `pool` route, or a standing order's `do: {task: <role>}`.
It can still file tasks for other roles. A continuation of its earlier work skips it and tries the next rule.

`task new`, `task set --role`, reopening a closed task, `up --task`, `later take` and `later sweep` refuse to assign work to a
pass, including through an old name. `work new --step` and `--plan` reject it before filing the work. An older task remains
readable and can be noted, closed or reassigned with `task set --role <seat>`. Its handoff is never queued again, and the
ticker removes old packets from the queue. When the last step's role is now a pass and an outside reply is overdue, the
owner is asked whether to send a reminder.

```yaml
roles:
  dispatcher:
    runtime: pass
    model: sonnet
    budget: 10
```

**Dispatch rules.** The crew file's `dispatch:` block is what the owner sets down for the pass; it is read for each
batch, so an edit holds from the next one. `orders:` are standing orders that code applies before any run: each takes
the notes of the batch's `[zmina]` lines it names and does one step, through the same ladder; a batch the orders
take whole has no run, and the model reads only what is left. `when:` names one of `watch:` (a watch's note),
`notice:` (the shift's notice about a role: `idle-holding`, `idle`, `busy`, `loop`, `blocked`, `ended`, `unstarted`; `role:`
narrows it, `dev*` is dev and its copies) or `from:` (a signal's sender: a role or family, `zmina`, another crew),
and `has:` narrows to a note holding those words. `do:` is one of `task: <role>` or `task: route` (with `title:`),
`tell:` (to `to:`, else the role the note is about), `restart: true`, `owner: <title>` or `none: true` (seen, nothing
to do); `text:`, `kind:`, `project:` go with a task, and `once_per:` (`url`, `subject`, `role`, `task`, `day`) keeps it
to one step for the same one, for a month. Texts may say `{text}`, `{subject}`, `{from}`, `{url}` (a watch's note),
`{role}` and `{task}` (a notice). A watch's note an order took is acked (`zmina watch ack`). `why:` says whose word it
is. `notes:` are lines the model reads before its own judgment, with the orders listed so it knows what code did;
it may propose a new order in its summary, never add one. `limits:` sets `nudges` (1–5), `owner_questions` (1–20 a
day) and `window` (30m–48h). The check refuses an order it cannot read (an unknown watch, notice or role, no step or
two, a field its notes lack, two orders on one line) and warns when the dispatcher is not a pass. Each step is logged
(`pass-step`) with who decided it: `order <id>` or `model`.

```yaml
dispatch:
  orders:
    - id: call-summaries
      when: {watch: calls}
      do: {task: sales, title: "Summary of {subject}", once_per: url}
      why: owner, 30 Nov
    - id: nudge-idle
      when: {notice: idle-holding, role: dev*}
      do: {tell: "{role}, you hold {task} and are idle: go on, or say what you wait for"}
    - id: clone-housekeeping
      when: {from: zmina, has: unpushed commit}
      do: {none: true}
  notes:
    - Work that fits no seat goes to the owner's list, not to the nearest role.
  limits: {nudges: 2, owner_questions: 4, window: 4h}
```

**Progress and incident reports.** `zmina recovery [--since 7d] [--until <RFC3339>] [--within 1h] [--json]`
reads local events. It counts task exposures to nudges, checkpoint resumes, restarts and reassignments.
A restart that clears a completed task is excluded. A new checkpoint or result revision, or a close on the
same task and seat within the window, counts as recorded progress. An acceptance, heartbeat or duplicate
revision does not. A later intervention can supersede an earlier one. A window still open at the cutoff is
pending. A dispatcher tell without a single accepted task at that seat is unbound. The JSON report names each
intervention and its evidence. These associations include ordinary rotations and handovers. They cannot
establish that an intervention caused progress.

The report groups repeated events by failure mechanism and case. A case needs a tracked line id or a task
episode on the same seat. A fresh work revision, reopen or change of seat separates episodes. A recent
repeated tool error can link a later busy timeout, idle stall or recovery hold in the same episode. These
are hypotheses for investigation. Events without case keys stay separate.

**Standing-order replay.** `zmina recovery replay [--since 7d] [--until <RFC3339>] [--candidate <file>] [--json]`
runs the current orders and optionally a replacement YAML document containing only a `dispatch:` block.
It reads the same local `told` batches for both, with up to 30 days of earlier events for the ladder and
`once_per`. It counts proposed steps, refusals, suppressions, changed batches and batches still needing a
model. It never runs a model or command, writes live dispatcher state, or acknowledges a line. The simulation
assumes local seats and successful commands. It cannot reconstruct placement, missing log history or model
steps. Recorded `pass-step` totals cover the same interval. Older logs lack a reliable join between a step
and a particular batch. Use `--until` for an exclusive end time, with `--since` measured back from it.
