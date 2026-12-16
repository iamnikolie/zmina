## The ticker

`zmina ticker install | uninstall | status` — every minute, PATH captured at install; its output
goes to `tick.log` next to the crew file. `status` also shows the last beat and the end of
tick.log. A PATH that changes later (claude moved by an upgrade) needs `ticker install` again. `tick.log` past 5 MB is
cut to its last 1 MB by the retention pass. Every program zmina asks a question of ends at a deadline: `launchctl`,
`systemctl` and `loginctl` at 30 s (a service manager whose bus is gone fails the command, it does not hold it), `ps`
at 5 s.

- macOS: launchd agent `io.iamnikolie.zmina` (`.<name>` for a named crew) in `~/Library/LaunchAgents`.
- Linux: systemd user units `zmina.service` + `zmina.timer` (`zmina-<name>` for a named crew) in
  `~/.config/systemd/user`, `OnCalendar=minutely`. The roles live in the tmux server the tick
  starts, inside the user manager: without lingering (`loginctl enable-linger`) they stop at
  logout; `ticker status` says whether it is on, `install` warns when it is off.
- Anything else: run `zmina tick --crew <file>` every minute from your own scheduler (`sys tick` is the same).

**The courier unit.** `ticker install` also installs a service that keeps `zmina _courier` running for the crew (see
below), with the same binary, the same `--crew <file>`, the same PATH, HOME and LANG, and its output in `courier.log`
next to the crew file (cut by the retention pass like `tick.log`, at 5 MB to 1 MB). `ticker uninstall` removes it too,
`ticker status` shows its state under the ticker's, and `ticker install` again restarts it, so a new binary path or
PATH takes hold. The service starts the courier again whenever it ends, whatever its exit status, and waits 10 s
between two starts, so a courier that ends at once (a crew file not there, a state a newer zmina wrote, another courier
running) is tried again every 10 s, one line in `courier.log` each time, and one that ended for a new binary or after
its 6 h is back within 10 s; the beat delivers meanwhile. The service never gives up: launchd `KeepAlive` with
`ThrottleInterval` 10, systemd `Restart=always`, `RestartSec=10` and `StartLimitIntervalSec=0` (no start-rate limit). The ticker's `AbandonProcessGroup` and `KillMode=process`
are in it too.

- macOS: launchd agent `io.iamnikolie.zmina-courier` (`.<name>` for a named crew), `~/Library/LaunchAgents`.
- Linux: systemd user service `zmina.courier.service` (`zmina-<name>.courier.service`), `WantedBy=default.target`.
  The names carry a dash or a dot no crew name has, so no crew's ticker unit is another crew's courier.
- `courier: off` in the crew file (`on` is the default; anything else is refused) keeps the unit out: `ticker install`
  installs none and removes one that is there, saying so. `ticker uninstall` removes it whatever the key says.
- A crew whose ticker was installed before the courier existed has no courier unit until `zmina ticker install` is run
  again for it (`zmina --config <name> ticker install`, or with `--crew <file>`); nothing installs a unit by itself, the
  beat included. `zmina doctor` says so in its `courier` line (warn, with the command). The same line says when the unit
  is installed and no courier holds `courier.lock` (warn, with the log to read), when a courier runs with no unit (by
  hand), and when `courier: off` is set (ok; warn if its unit is still installed). It looks at `courier.lock` with one
  non-blocking shared lock it lets go at once: it never writes or removes the file.
- A courier started by hand keeps the unit's courier waiting (it ends at once, as any second courier does, and is
  started again every 10 s) until the first one ends; then the unit's takes over.

`zmina sys tick` (the units run `zmina tick`) is one beat, under a lock shared with every other zmina command (a command waits up to
30 s for it, then fails naming the pid that holds it). A role tmux does not answer about is left
alone for the beat — never taken as ended; a role being put down is left alone too, for 75 s. A restart or
release the ticker began is saved with the down (`pending` in the role's state): when the beat that began it died
during its wait, a later beat finishes it (`restart-late`, `released-late`). A down with nothing saved (a `zmina down`
or `sleep` whose process died during the wait) stops counting after 150 s (`down-stale`), and the dispatcher hears
`<role>: went down halfway … stays down`.
A line typed or posted and a session started are saved at once, under the beat's lock (`state.json` written again):
a beat killed after them, or a save that fails at its end, does not type or start them twice. A save that fails
there stops the beat's further typing and starting, and says so.

`zmina _courier` (hidden; the ticker's install puts a service beside the ticker that keeps it running, see The courier
unit above, or run it by hand) repeats the delivery step of the beat (`zmina sys tick
--deliver`: no start, no trim, no renotify, no sweep, no `LastTick`) while it lives, so a line that waits for a role goes
when the role can take it, not at the next beat. Every `--poll` (250 ms) it stats `state.json`; it runs a pass when the
file changed (its own save too), when a role's wait is over, or when the crew file was read again (it is read when its
stat changed, its warnings said then, not at every pass). Between those it takes no lock and asks tmux nothing. A role
that is waiting and cannot take its line (busy, a draft, a dialog) is asked again after 1 s, 2 s, 4 s, up to 15 s, whatever
else changes the file; a role whose line went starts over. A lock another zmina holds is skipped at once, without a word.
A role whose try was slow (a tmux that answers slowly) waits at least ten times what the try took, and a try over 2 s ends
the pass, the lock let go. A pass that fails (a state that could not be saved) backs the whole courier off: a minute
doubling to 5 minutes, so a line is never repeated faster than the beat alone would. It ends with exit 0
when the zmina executable on disk is another file than it started from, after `--max-life` (default 6 h; 0: no limit),
and on SIGINT, SIGTERM or SIGHUP; with exit 1 on a state a newer zmina wrote or a crew file that is not there. The start
and each end are one event, `courier-start` and `courier-stop` with its reason, and what its passes log (a line given,
a try counted) is by `courier`, not by `ticker`: `zmina log` shows `by courier` for it. One courier runs per crew (`courier.lock` beside the state, not the state
lock): a second prints that one runs and exits 0. The beat stays what it was and stays the safety net: a line held back by
a time (the gap after a failed try, the settle time after a slash command) is looked for again every 5 s
until it can go.

0. Alarms whose time has come ring, once each (see Alarms): a reminder for the owner becomes a check on the todo,
   a parked item comes back to it, a role is started if down and gets its line queued, another crew is told.
   A role's alarm waits while the shift is stopped. The notify commands and the tells run after the beat,
   outside the lock.
1. A role that was up and is gone is noted `<role>: ended (held T-12), status 1, last screen
   screens/<role>-<time>.txt`: its tagged window stays after its process ends, and the ticker (or a
   start that finds it dead) saves its last 60 lines and exit status, then removes it; 20 screens per
   role are kept. `ls` shows the end.
2. Each `keep: always` role that is down is started again — at most once per 5 min per role, never
   one put down by hand with `zmina down` (until its next `up`), never while a claude outside zmina
   holds its name. Two ends in a row within 10 min of a start mark it **broken**: noted
   `<role>: dies on boot …` and not started again until a hand `zmina up`. The dispatcher is always
   `always` (and never marked broken). A session that ended before its boot turn was over (no turn of
   this start ended) is a **lost boot**: the end's note adds `it ended before its boot turn was over (2
   in a row): not started again for 15m`, and the ticker waits 5 min after the first, then 15 min after
   each next one in a row, before it starts that role again (the dispatcher too); an end after a boot,
   or a `zmina up`, clears the row. While the host is short of memory (Linux: MemAvailable under 512 MiB
   or under 5% of MemTotal, or `/proc/pressure/memory` full avg10 at 10% or more; macOS: the kernel's
   pressure level critical), read before each beat, the ticker starts no role again (this item and
   reconcile's restarts): the dispatcher hears `<role>: not started, the host is short of memory
   (MemAvailable 380 MiB of 7.8 GiB); …` once (`start-held` in the log), until a beat finds memory
   enough (any beat, one with no role to start too): the next shortage is told again (priority: Rules). A start by hand, a schedule's or an alarm's is not held.
3. **Schedules.** At each due time the ticker records a task (`by: schedule`), queues
   `[zmina T-15, scheduled] <prompt>` for the role and starts it if it is down. The schedule key
   combines the role, cron expression and crew timezone. Editing the prompt keeps that key.
   A new run drops earlier open runs of the same key with the note `superseded by T-<new run>`
   and removes their queued prompts. Older scheduled tasks with no key count as runs of the
   role's current schedule unless `schedule` is also a current or former role name. In that case
   the ticker leaves unkeyed tasks alone. After an interrupted save it reuses the recorded task.
   A task waiting for the owner or a named person stays waiting and allows the run. A
   `fresh_each_run` role keeps its conversation in that case. Waiting for a role, another task
   or the pace still blocks the run, as does a wait the owner has answered or set aside.
   For any blocking task, the dispatcher hears `<role>: scheduled run skipped, still holds T-15`
   once per set of blockers. The second consecutive skip adds one look to the owner's todo
   (`by: zmina schedule`). Closing the look silences it until a run goes. That run closes any
   open look. Changing or removing the schedule clears its skip history and closes its look.
   A changed schedule counts from its change.
   A run waits while its plan is ahead of the weekly pace (Limits). Across a daylight-saving
   change a time that does not exist that day does not fire, a repeated one fires once. Nothing
   starts while the shift is stopped.
4. Notes: busy past `stuck_minutes` → `<role>: busy for N min on T-14` (once per busy stretch);
   idle past `idle_minutes` with no active task and nothing queued → `<role>: idle for N min, no
   active task`, past `idle_task_minutes` holding an open task → `<role>: idle for N min, holds T-14 open,
   waiting on nothing` (each once an idle stretch; never for the dispatcher or a released role,
   below); a seat of the crew file past `expires` and down → `<role>: seat expired …` (once); a temporary role (`zmina seat add --temp`) past `expires` is released, then removed once down → `<role>: temporary seat expired …; released and removed` (Temporary roles); a seat told to go on that
   did not (Restart, Go on) → `<role>: holds T-5 open and sat idle 10m after zmina told it to go on …` (once).
   **Repeated failures.** Three distinct calls in one busy turn with identical input and the same error
   produce a `loop` notice for a role with one open task. The signal uses recent Claude foreground tool
   results or Codex command completions. A success, changed result, new prompt or deliberate wait breaks the
   run. The report retains counts and times only. Ambiguous or missing evidence can leave a loop undetected.

   **Automatic recovery.** With `recover_stalls: true`, a loop or idle role past `idle_task_minutes` can
   receive one nudge per accepted task handout. This needs a native inbox, a live matching worker and a
   reader of prompt and background activity (currently Claude). A draft, attached terminal, recent owner
   message, active background job, uncertain delivery or unreadable ledger blocks it. If the nudge reached
   that session and the same task has not moved for ten minutes, the next idle check can send a current
   handoff packet and a pointer to a verified checkpoint of that generation. The same worker keeps the task.
   A missing checkpoint, continued busy loop or another ten minutes without progress after resume sends
   the case to the dispatcher. Missing receipts hold further attempts. This policy sends no terminal keys,
   restarts no process and does not change task ownership.

   **Release**: a `keep: manual` role (not the dispatcher, a scheduled one too) with
   `release_idle_minutes` (its own, else the crew's; `off` or unset: never) that has sat idle that
   long — booted, nothing queued for it, its input line on screen and empty (Claude Code's dim
   suggestion is no draft), no terminal attached — is released. Holding no task, it goes down at
   once. Holding tasks, it first gets a short `[zmina release]` locator to a role-shaped checkpoint
   request file. Read that file; for each task save `zmina task checkpoint <id> --file <json-file>`
   using its named sections, then `zmina task park <id> --note "<what remains>"`, then stop.
   A task not parked after 3 min (and once idle again) is parked automatically with its title,
   latest Note, references and last status. Missing, stale or unreadable checkpoints mark that
   fallback handoff `incomplete`; a status sentence never becomes a worker checkpoint. A draft
   in the input line or a new task for it calls the
   release off (`release-off` in the log; it is released again after another idle stretch); a
   dialog or an attached terminal makes it wait. The dispatcher hears `FYI released dev2 after 45m idle
   → L-15, L-16`; the log has `releasing`, `released` and a `down`.
5. Watches that are due run (their sources outside the lock), and their news joins the notes.
6. A role is **booted** once the conversation of this start shows its boot turn over (a turn that
   ended after the start: a resumed conversation's old turns do not count), or once it has been up
   `boot_grace`, whichever comes first, and stays booted until its next start (the turn its first line
   starts is not a boot); so its first line goes at the first beat after it read its boot, not minutes later. When the dispatcher is booted and idle, the waiting signals and notes go to it: posted to its
   own channel, everything in one post (see Delivery; its acked lines also into a turn it is in), else typed as one line: `[zmina] mr-watch: !35 … · designer: ended · director: busy for 95 min on
   T-3`. Then each other role that is booted and idle gets its first queued line; a line
   tmux refuses, with nothing of it left in the input line, is tried three times, at least 55 s apart (passes seconds apart
   count as one try), then kept as failed (`zmina lines`); one that may have reached the pane is failed at once, to be looked at. A slash command typed into a role (a trim's, a queued `/rename`) leaves no line
   to wait for: nothing more goes to that role for 15 s. A typed line is sent or not left
   typed: Claude Code can take a long line typed in one burst, its Enter with it, as a paste and keep it in the
   input line, so a line still there a moment after its Enter gets Enter again (twice), and one that stays is
   cleared (C-e C-u, never C-c) and waits for the next beat. A typed line has to land: the role's status changes
   when it takes a line, but a line still in the input line has not landed whatever the status says (a message
   through Remote Control moves it too). Until it lands, nothing more is typed into that role, and once it has, a role that
   a background shell keeps off idle gets the next line only when its conversation shows a turn after the first, or 10 s
   after it was typed (its status says busy before its conversation does); after 90 s a line
   still sitting in the input line gets Enter again — even while a background shell keeps the role off idle —
   one gone from it without status confirmation is kept as failed
   (`typed, acceptance unconfirmed; inspect before retry`) rather than replayed. Look at the role before
   `lines retry --unclear`: it may have read the line. A remaining own draft is kept as failed
   (`typed, never taken`) after three tries and taken out of the input line.
   «Idle» here also covers a role at its prompt whose status stays off idle because a background shell or agent it
   started still runs: its transcript's newest line ends a turn (an end_turn reply, the turn's closing system line)
   and its input line is on screen and empty. A compaction's own lines (its summary, a `/compact` and its output, told
   by how Claude Code marks them and where they stand after the compaction's boundary, never by how a text starts)
   start no turn: a role Claude Code compacted while idle, or one given `/compact` (once or several times in a row), is still between turns, and its
   lines go without waiting for a turn of the owner's; one compacted mid-turn is still in it, and a request after the
   compaction is a turn like any other. Never a role that shows a dialog. Release and trims still wait for a
   plain idle, so a role with a background process running is never put down or cleared under it.
7. **Restart** (before trims): a role holding an active task (never the dispatcher: its recovery pack and
   `context_max` do that job; a role holding none is trimmed as below, or restarted after its task) is restarted fresh from its own note instead
   of carrying a large conversation, when its last turn's context is at or over `restart_at` (default 250k), or
   when it has sat idle `restart_idle` (default 1h) less 10 min with over 100k: the note is
   asked for while the conversation's cache is still warm, so the restart spares the cold wake that would write the
   whole conversation again. Both keys are the role's own, else the crew's, else the default; `off` turns either off.
   When, for `restart_at`: a Claude role on its own channel is looked at as each of its turns ends (its Stop hook,
   the one that posts its queued lines), so a role that is busy all day is caught between two turns. A turn that
   ends at or over `restart_at` flags the conversation (`restart-due` in the log, once) and, with no current note,
   the role is asked for it then (what holds that ask back is logged once: `restart-held`, Restart); the first beat once the role has sat 90 s since its last turn's end, with no new
   turn begun, puts it down: no idle wait of 5 min, but a role that ended its turn waiting for a peer's direct reply
   (a developer and a reviewer over `SendMessage`) is not taken at the very next beat, so a reply sent in that
   window still lands, and each turn the reply begins starts the 90 s again. The same 90 s follows the turn in
   which the role wrote the note it was asked for. A turn that ends
   at or over 80% of `restart_at` (200k) gets, once a climb, `[zmina] restart ahead: …`: the same file of
   checkpoint requests, to write now and to save again at the end of later turns that moved the work, so that at
   `restart_at` the note is there and the restart costs no extra turn (`restart-note` in the log; nothing waits on
   it, nothing is called off or given up for it). A climb ends when a turn ends under 50% of `restart_at` (125k):
   after a compaction or a trim in the same conversation the next climb to 80% is asked again, once; a size that
   only dips (60%) asks no second time. A role with no such hook (a Codex role, `delivery: tmux`, one
   started without zmina's hooks) and a flag that is not there (a turn's end the hook missed) are seen by the beat
   alone, once the role has sat idle 5 min. A task closed or parked while the role holds another is no different
   from any turn's end: over `restart_at` it is restarted then, for the tasks it still holds.
   Only between turns, plainly idle: booted, idle (no dialog), nothing queued or posted and unseen, its input line on
   screen and empty, no terminal attached, no background work it started still running (a `run_in_background`
   shell, a Monitor, a background agent: launched anywhere in its transcript and neither reported ended nor stopped with `TaskStop`; the log
   says once which ones hold it, `restart-held … background b1 running`, since a launch whose end was never
   reported holds it for good), and no line of the owner's to it (Chat, its terminal, Remote Control; read in the
   transcript's last 4 MiB; zmina's boot line and any session's message, mid-turn too, are not his) in the last
   15 min. The note is each task's
   checkpoint: one saved since the role's last turn began is the note already, and the role is restarted at once.
   Else it gets `[zmina] restart: …`, a short locator to a file of role-shaped checkpoint requests: save each with
   `zmina task checkpoint <id> --file <json-file>` as the last write of the turn, do not park, then end the turn
   (its own `task set <id> … --note` after it keeps the note: Checkpointed release). Once every note is saved and the role is
   plainly idle again, it goes down (`/exit`) and starts fresh in its first task's worktree, and its first lines say
   why, then hand it each task's packet with the note in it: `[zmina] restarted fresh: context 262k over restart_at
   250k. Your note: T-5 7b2b6944f4c7, in each task's packet that follows. …` (Talk shows it as the conversation resets),
   then `[zmina T-5] Read handoff packet …` to accept as after `up --task` (queued before the start: `zmina skill restart`; each such restart is told as a record, `zmina skill rotations`). A new task, a draft, the
   owner's line or another conversation calls the ask off (`restart-off`; asked again after 30 min; a role that
   closed or parked its last task instead is not paused: after a task, below, applies to that close); no note within
   10 min gives it up for that conversation (`restart-off`, and the dispatcher hears `<role>: wrote no note
   within 10m0s …`), and `context_max` trims it as before; a role that wrote its note and then was not plainly
   idle for those 10 min (a line came as the note's turn ended) is called off, not given up. One left idle with an
   open task by an ask called off is told to go on (Restart, Go on). The log has `restart-due`, `restart-note`, `restart-asked`, `restarted` (with why and
   the notes' revisions), `restart-off`, `restart-held`, `go-on` (with `go-on-void`, `go-on-retired`, `go-on-renewed`) and `restart-failed`; `zmina usage` counts the restarts. A role asked for its note is not trimmed or released meanwhile. A peer's `SendMessage` that reaches the old session in the seconds between its `/exit` and its end
   is lost with it: the fresh session never sees it (zmina's own lines wait in its queue).
   **After a task** (`restart_done`, default 150k, the role's own, else the crew's; `off`): a role that holds no
   active task, whose own task was closed `done` (`task done`, a result accepted) after its current start, and whose
   last turn's context is at or over `restart_done`, is restarted fresh once it has sat 10 min since that close and
   since its last turn, plainly idle as above (so the owner's line in the last 15 min holds it too), and it got
   no line after the close (a peer's message, the owner's line or Chat, a zmina line, a background report; read in
   its transcript, and its queue): it went on with other work then, a review loop paused mid-way perhaps, its
   conversation is that work's, and `context_max` bounds it. No note is
   asked for: the result is in the ledger. It starts in its own dir (the task's worktree may be removed once
   merged); its first line: `[zmina] restarted fresh: task done: T-5, context 180k over restart_done 150k. You hold
   no task; what it ended with: zmina task show T-5. The conversation before: …` Only the ledger tells: a role that closed no task of its own
   in this run (one the owner talks to directly) is never restarted by it, whatever its conversation says; a
   dropped or parked task does not count. A task reopened or handed to it in the 10 min makes it hold one again.
   Once restarted its start is later than the close: once a task. Logged as `restarted`
   with the task and `task done: …`.
8. Context: a role with `context_max` (its own, else the crew's; `off` opts out) whose
   conversation fills more than that (the last turn's tokens in its transcript,
   `<namespace>/projects/*/<session id>.jsonl`), idle for 5 min, its input line on screen and empty
   (a half-typed line would swallow the command; a dialog has no input line), nothing typed into it
   this beat and nothing waiting for it (for the dispatcher: no signals or notes), gets `/compact` —
   the conversation goes on, summarised. A compaction also reaches a role whose turn is over while a background shell
   or agent it started keeps its status off idle (a dispatcher with a watcher running would otherwise never be
   compacted); a clear does not. Idle counts from the later of the status's change and the turn's end (a role off
   idle whose turn end is unknown is left alone). Over its limit by more than a quarter, it waits 2 min idle instead
   of 5: a dispatcher that gets a line every few minutes is seldom idle for five. With `context_action: clear` it gets `/clear` once idle
   `idle_minutes` and with no terminal attached, and then its boot line on the
   next beat, before any signal: a fresh conversation (`resume: always` then resumes that one). A
   role holding an active task is compacted, never cleared. At most once per 30 min per role;
   `zmina log` shows `compacted` / `cleared` with the size; then a seat with an open task and no turn since is told
   to go on (Restart, Go on). A conversation already over the limit
   on its first turn after a trim (a boot that alone fills it) is trimmed again once it grew limit/4
   past that; each time the dispatcher hears `<role>: fills 60k right after a trim, over its context_max 50k …`.
   That first turn counts only once the trim took — a compaction written after the `/compact`, or the new
   conversation a `/clear` started; a trim nothing shows of in 30 min is let go (`trim-unseen`) and tried again.
9. Screens: each up role's screen and transcript end are read. No input line for 3 min (a dialog,
   a login, a permission question) → `<role>: no input line on its screen for 3 min, waiting on:
   <the screen's last lines>` (once per stretch; `waiting on a question:` or `a permission prompt:` when
   Claude Code's session file says which); a role still booting with no input line 45 s after
   its start is held by a dialog and nothing queued reaches it → `<role>: up 60 s and still no input
   line, a dialog holds its boot and its queued lines wait: <the screen's last lines>` (once; `a question`
   or `a permission prompt` for `a dialog` likewise). A last turn that ended in an API error →
   `<role>: its last turn ended in an API error: …` (once per failed turn, from its `StopFailure` record or
   transcript; kinds: Failed turns). A usage-limit notice at the
   bottom of the screen → `<role>: stopped by a usage limit: …` (once per stretch). Folder trust in
   a role's own task worktree, and a kit role's own `dir:`, is answered (`trusted` in the log).

### State — the lock and state.json

The lock file `lock` has a record beside it, `lock.holder`: pid, the command's verb, when it took the lock and the phase
it is in. Whoever takes the lock writes it (one small write, no sync; a write that fails fails nothing) and clears it
before letting go; the beat updates its phase at each big step and per role, in memory and in that file only. It is
advisory: nothing decides by it. `zmina sys lock` reads it.

**What the beat asks tmux and ssh under the state lock, and why.** No ssh: the node's round (`meshTick`), an alarm's tell to
another crew and its `notify` command run after the lock is let go. The waits run outside it too: for a released or restarted
role's claude to end (`ExitWait`), and the watches' sources. What stays under it, each because the act and its record must be
one step that no other zmina can come between:
- a role's probe (`list-panes`, one a role a beat; every call below asks it first for the pane): whether a role is up decides
  ending, starting and settling it, all recorded in the same hold — a probe before the lock could miss a start or a down another
  command made while the beat waited for it;
- a start (`new-session`: an always role, a reconcile restart, a schedule, an alarm, a restart's fresh start in the second
  hold) and a kill (a dead pane, after its screen is saved; an orphan): a start outside would race `zmina up` of the same role and
  leave two, and the start's record (its time, rotation, hand-out) is what the next command reads;
- `KeepScreens` (`if-shell`, `set-option`) only for a pane its crew's start did not tag (an older zmina's);
- reading a role's screen (`capture-pane`: dialogs, screen rules, its input line, an exit dialog, a last screen) where what is read
  is judged against the state of that beat (a dialog's first sight, a line typed and not seen, a draft);
- typing (`send-keys`: a line, a doorbell, `/compact`, `/clear`, `/exit`, a dialog's answer): a line is saved as typed at once
  (flush), so a beat killed after it never types it again, and a command that delivers too (`zmina send`, the courier) cannot
  type the same line twice;
- `Attached` for a seat that ended (whether a terminal held it).

State: `~/.zmina/state.json` (version 10; an older number reads as it is, the first format is read and
kept as `state.json.v1.bak` on the first save; a state with a higher number than the zmina's own is
refused by every command, the beat and the courier, which write nothing and say to upgrade zmina,
and `zmina sys state recover` leaves it alone). Part of it is what zmina saw and could see again; most is what it was told or
decided — holds, broken marks, queues, last session ids, schedule progress, watch fingerprints —
and exists nowhere else. It is written whole (rename) and never over a file zmina cannot read: see
`zmina sys state recover`; the state before each write stays beside it as `state.json.prev` (a beat
writes it after each line it types, so `.prev` may be from the same beat). A command that fails saves
nothing of what it changed (a line it typed or a role it started is saved the moment it happens); one that fails
after part of its work — several roles of which one would not start, a sleep whose alarm could not be written, a
watch whose source failed — saves that part. Watches no longer in
the crew are dropped from it. A role missing from the crew file keeps its state while it is missing for a moment
(an edit, a merge, a rename and back): the ticker drops it after 10 beats in a row, keeps a copy in
`pruned/<role>-<time>.json` beside the state and logs `pruned`; a role that comes back starts the count again.

