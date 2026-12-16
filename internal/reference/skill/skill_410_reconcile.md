## Reconcile — seats the ticker brings up and takes down

`reconcile` in the crew file is one rule: a seat that holds an open task should be up. It has two moments: when the task is given
(`assign`) and every beat (`restart`, and `orphans`, which is the same care for a session nobody owns). Off when the key is absent,
and then nothing here happens. `reconcile: on` turns every part on (`tries: 3`, `orphans: down`); `off` turns it off; a block names the
parts it wants and a part it does not name is off: `reconcile: {assign: true, restart: true, tries: 2, orphans: report}`. `assign` and
`restart` are true or false (`on`/`off`, `yes`/`no` read the same), `tries` is 1 to 5 (default 3) and `orphans` is `down`, `report` or `off`; another key is an error.
`zmina doctor` has a `reconcile` line while any part is on, a warning when `restart` or `orphans` is on in a spare crew (no ticker: they
never act there), and one for each orphan session alive. Every zmina that works the crew's directory must be this build or
newer before it is set: an older one only warns of the unknown key.

- **Assign.** A task given to a seat that is down starts the seat on it, as `zmina up <seat> --task T-n` does: in the task's worktree,
  on the conversation the task recorded when one fits, the packet handed with the start. Only when the owner's hand, the cockpit, the
  ticker (its sweep) or the dispatcher gives it: a task one seat gives another is recorded as with the key off (the hint, no start), so
  that seats cannot start one another in a chain. It applies to `task new` (also `--route`:
  a copy the routes name, `dev#2`, is started as `up dev --as 2` is), the ticker's later sweep, `task set T-n open --role <seat>`
  (a task waiting on the owner is not started for: it waits) and `later take L-n <seat>` without `--resume` (with it the start is
  `--resume`'s, once). The dispatcher is never started by a task: the ticker opens it, on its own resume policy. `task new` prints
  `dev up as zm-dev for T-1` under its first line, which stays as scripts read it (under `--json`, on stderr: stdout is the task).
- **Not started.** The task is recorded as it always was, and the hint `zmina: dev is down: zmina --crew … up 'dev' --task T-1
  starts it on the task` stays, with ` (not started: <why>)` after it; `later take` says `dev not started: <why>`. The task stays
  open and the usual note about a task a down role never took follows after 5 minutes (and `restart`, below, starts the seat when
  the way is clear). No seat is started that is: asleep (its alarm wakes it), broken, going down, put down by hand (`zmina down`:
  only `zmina up` starts it), a seat past its `expires` (a temporary role past it is not started by any start, `zmina up` included, and is removed: Seats), or of a held plan (its boot is a model call); nor in a stopped
  shift or a retired crew. A seat that is down and holds other work is not started for a new task: that work comes first, and
  `zmina up <seat>` hands it all. A worktree that is gone is a refusal. A seat that was started and whose packet could not be handed
  is up: `zmina: dev is up, but its packet was not handed: <why>`, never "not started". The start keeps the seat's count of failed
  starts (Tries, below) where `zmina up` clears it. Events: `assign-started` and `assign-refused`, beside the `up` the start logs.
- **Lines.** `zmina send <seat> --when-idle <text>` for a seat that is down starts it when the line is the owner's, the cockpit's or the
  dispatcher's: as `zmina up <seat>` does, resume policy and the tasks it holds handed. Never a line from one seat to another (seats
  would start one another in a chain), a slash command, a line for the dispatcher, or for a copy (`up --as`). The reply ends `; dev is
  down: started it` or `; dev is down: not started (<why>)`, by the reasons above. A line has no net: a refusal reaches the sender
  only, and the line waits as it always did. Events: `line-started`, `line-refused`.
- **Answers.** The owner's answer to an ask whose role is down starts that role on the ask's task, when the task is its own and
  open or waiting, by the same start and the same refusals as Assign; the answer is then queued for it (Todo). An answer another
  role records starts nothing. Events: `answer-started`, `answer-refused`.
- **Released is not put down.** With `assign` on, a seat the ticker released (`release_idle_minutes`) is not held: a task given to it
  later starts it, which is the case this key is for (without the key it stays held, as `zmina explain` has always said).
- **A routine down.** The dispatcher puts a seat down after its work as a matter of course, and a seat held for that would never be
  started again by a task. So with `assign` on a `zmina down` run by a seat of the crew (the dispatcher) on a `keep: manual` seat that holds
  no open task leaves it not held (event `down-routine`), and a task given to it later starts it. A down by the owner's hand or the
  cockpit, of a seat that still holds an open task, of a `keep: always` seat, by a Codex session no seat owns, and `zmina down --shift`, `down --until` and
  the rest, stay held: down on purpose, only `zmina up` starts the seat. Without the key a down is held, as it always was.
- **Restart.** The beat starts a seat that is down and holds at least one open task (not one waiting on the owner or another, parked
  or closed), the way it starts a `keep: always` one, with the same guards: not stopped, held, asleep or broken, no session of its
  name outside zmina, its plan not held, and 5 minutes since its last start. Not for a copy (a copy is gone once down: its tasks wait
  for `zmina up`, and each line still in its queue or failed list is dropped with a `dropped` event and its card closed), a temporary seat past its `expires`, or a seat going down or being released. It starts in the directory it ran in
  when that is still there, hands the tasks it holds as after a crash (Rotations, `crash`) and tells the dispatcher once, an
  `FYI`: `dev: started again (holds T-5)`. At most 2 seats other than the dispatcher are started in a beat (a reboot does not start
  every seat at once); the rest wait for the next. A plan hold only delays: the beat after it ends tries again. Events as ever: `up`
  and `ended`.
- **Tries.** With `restart` on a start that fails, or a session that ends within 10 minutes of its start, is a try: the pause before
  the next start doubles with each one in a row (5, 10, 20, then 40 minutes) and `tries` of them mark the seat broken: not started
  again until `zmina up`, one note, `dev: could not be started 3 times (last: <why>); not tried again until zmina up dev`. Ends
  that came soon after a start give the note a `keep: always` seat gets, `dev: dies on boot …`, after `tries` of them (a `keep: always`
  seat after 2, as ever). The dispatcher is never marked broken: it is told once (`dispatcher: could not be started 3 times …`,
  heard once it is up) and tried again on the pause. `zmina up` clears the count. A seat wanted up for its task alone is also started
  again only 6 times in 24 hours: it may live past ten minutes each time and still never finish what it holds. The seventh time it is
  marked broken, with one note, `dev: started again 6 times in 24h and still holds T-5, so it is not making progress; not started again
  until zmina up dev`; `zmina up` begins the count afresh (the starts are `reconcile-restart/<seat>/<time>` keys of `record_notified`).
- **A terminal attached.** With `restart` on, a seat whose session ended while a terminal was attached to it is left down and held,
  with the note `ended with a terminal attached: left down (zmina up dev)`: whoever sat there most likely ended it. A detach in the
  same minute looks the same as a crash; `zmina down` and `zmina down --until` are the ways to keep a seat down on purpose. The dispatcher
  and a `keep: always` seat are always started again.
- **A session outside zmina.** A seat that should be up but whose session name runs outside zmina is not started (as ever) and the
  dispatcher is told once: `dev should be up (holds T-5), but a session named zm-dev already runs outside zmina (pid …): end it,
  then zmina up dev`, again only after that session has been gone.
- **Orphans.** A session of the crew's tmux server that no role of the crew file names, and that is no copy of one, is reported
  once, with the tasks it holds named (`holds T-5`); told again after it has been gone and returns. With `orphans: down` it is also
  taken down, but only when all of these hold: the shift runs; this crew's zmina started it (its pane carries the crew's own tag, a hash of the crew file's path, so that crews sharing a tmux server tell theirs apart); no state is kept
  for it, or its role has been missing from the crew file for 10 beats (a mistyped edit is not acted on); no active task is its
  own; nothing waits in its queue; its registry entry says idle for `idle_minutes`; and no terminal is attached. Its last screen is
  kept (`screens/`), it is killed (no role says how it exits) and the dispatcher gets an `FYI`; event `orphan-down`. A session that
  holds tasks, or that is not shown to be this crew's (tagged the old way, or not at all), is only reported; a session of another crew on the same server is not even reported. `orphans: report` never takes one down.
- **Where it lives.** No field was added to `state.json`: the count of tries is the role's `quick_ends`, the broken mark its `broken`,
  the terminal rule its `held`, and what was told is in `record_notified` (`reconcile-outside/<seat>`, `orphan/<session>`, cleared
  when the session is gone). The beat has a phase of its own, `orphans`, only with `orphans` on.
- **What stays down.** After `zmina down --shift` and `zmina up --shift` the seats stay held until `zmina up`. A task of a dead copy (`dev#2`)
  is not reconciled; the `ended` note lists it. An instance of a role with `instances:` is (Routes, Instances). A role that was removed from the crew file and still holds a task is an orphan that
  is reported, never taken down.
- **The review loop** goes by the same reasons when `assign` is on: an author seat the owner put down by hand is not started on a
  reject (the dispatcher gets the usual one note, `dev not started: it was put down by hand`), and a retired crew or a seat past its
  `expires` is not started for a review. With the key off, or `assign` off, it is what it always was: a stopped shift, a seat asleep or
  broken and a plan held are the only reasons, and zmina up's start clears a hold. It is not held to who gave the work: it is zmina's own.

