## Log

`zmina log [--since 12h|3d] [--role r] [--task T-14] [-n|--last 50] [--full] [--json]` — ups, downs, ends, broken
roles, stuck/idle/expired notes, lines told or typed, keys, sends, tasks, seats, `route` (which seat a new task went to
and what the routes said, see Routes), scheduled runs, restarts, `beat-gap` (a beat more than 5 minutes after the one
before: the machine slept or the ticker stood still, for how long, and `ended meanwhile: …` the seats the beat found ended;
the dispatcher hears `the ticker was silent 85h (since 11-22 07:04); ended meanwhile: dispatcher, dev` unless the machine
slept through it (macOS: it woke after the last beat, and this beat came within 5 min of the wake; a longer silence after
the wake is told however briefly it slept) and no seat ended; the owner hears every silence of more than 15 minutes, slept
through or not, once: a reminder that rings on the next beat, pushed as every reminder is (`notify` for `reminder`, the plugins) but
not put on the todo, since it is news and not a check to close, `The shift stood still 50m (22:02–22:52): the machine slept.` or `…: the ticker did not run.`, and
`Seats that ended: dev.` when some did), `start-held` (the host short of memory: the
ticker starts no role again; The ticker, item 2; or another crew's start going first: Rules, The priority rule), the review loop's `review`, `review-verdict`, `review-minors`, `review-reopened`, `review-stalled`,
and with its verify `review-verify`, `review-held`, `review-unverified` (Review),
each with who did it (`hand`, `ticker`, `schedule`, or the role) and, after a task's or parked item's id, its title
(`accepted T-14 (fix the login)`); one line of at most 160 characters per event,
`--full` whole. File `~/.zmina/events.jsonl`,
rotated at 10 MB: `events.jsonl.1` is the newest older file, up to `.5` the oldest, and a sixth is dropped (log reads them
all). The rotation takes a lock (`events.jsonl.lock`), so two processes that log at once lose no line and replace no
file. `message-skipped` is a report record that reconcile skipped (once per file and error: `message-skipped <id>.json:
why`, zmina doctor names it), `retention` the daily pass's counts.

The state lock leaves two events, crew-wide (no role): `lock-wait` when a command waited 5 s or more for the lock
(`waited=12.4s holder=sys+tick holder_pid=4242 holder_for=11m2s holder_phase=roles/dev`, `gave_up=yes` when it ran out of
`LockWait` and failed) and `lock-held` when a hold lasted 10 s or more (`held=4m10s verb=sys+tick phase=roles phase_for=3m58s
step=roles/dev step_for=1m3s tmux=capture-pane tmux_for=9.8s tmux_calls=212 tmux_total=47s ledger_reads=3 ledger_total=240ms
phases=…`: the phase it spent longest in, the one thing in it that took longest, the slowest single tmux call, how many tmux
calls the hold made and their time in all, how many times it read the whole task directory and for how long, then every
phase longest first). The beat reads tmux and Claude Code's session registry before it takes the lock: the state as it
stands, then one `list-panes -a` and each session's screen, and for each role up here its session, the end of its
conversation and its fresh start (a Codex role's rollout too), which the roles and steps under the lock (trim and
start-size among them) read from. A role whose state differs once the lock is got (another command started, restarted,
typed into or put down it meanwhile) is read live, whatever the look's age. A look older than 5 s when the lock is got
(it was waited for) is not used: the lock is let go and a new look taken outside it, three times, then one under the
lock. What an action is decided on is read live: the input line, whether a terminal is attached, the screen a trust
answer is chosen on, a dead pane's exit status. Before the beat first types into, presses keys in or kills a role's
pane, it asks tmux for that pane again and acts only when it is the one the look saw, in the same state; the role is
read live from then on. The ledger is
read once a beat, and again only after the beat writes a task. The beat's phases are `reconcile`,
`notices`, `limits` (only with plan limits read), `alarms`, `roles` (a step per role), `orphans` (only with `reconcile: orphans`), `rotations`, `notes`, `deliver`, `trim`, `start-size`, `reconcile-end`, `finish` and the final
`save`; what a command does before its first mark is `run`. Verbs are the command (`sys tick`, `task set`; a space is `+` in the event), never its
arguments; events from before the move to `sys` say `tick` for the beat. `zmina doctor` counts them for the last 24 h.

