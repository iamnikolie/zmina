## Restart — hand-out, failed start

**Inside a turn.** The ticker compacts and restarts only between turns, so a long turn ran on past `context_max` (329k
at 250k). A Claude role with `context_max` (else, not the dispatcher, `restart_at`) has a `PostToolUse` hook (`zmina
_context-check`): after each tool call it reads the size the turn reached in the transcript and, past that bound, adds
for the model `[zmina] context: your conversation holds 329k, over its context_max 250k, and this turn is still going.
… finish the step at hand, save your checkpoint if you hold a task …, and end the turn.` Once a conversation, again
each time it grew a quarter of the bound (`hooks/<role>.context.json`); a subagent's calls are not counted. A role
started before this zmina gets it at its next start. A role holding an active task (not the dispatcher) whose
`restart_at` comes before its `context_max` (180k, 250k) is told at `restart_at` (`… over its restart_at 180k …`):
the ticker restarts it there, between turns, and a long turn would carry it on to `context_max` first. The ledger is
read only past `restart_at`.

**At a turn's end over `restart_at`.** What holds back the ask a turn's end would make is logged once a conversation and
hold: `restart-held … at a turn's end over restart_at: the owner wrote to it in the last 15m` (also `a line queued for it`,
`its last ask was called off in the last 30m`, `a terminal attached`, …). The next turn's end, or the beat once the role
has settled, asks once it is gone. The note's request says to save each checkpoint as the last write of the turn and
then end it: the restart comes between turns and the role resumes from that note.

**Go on.** The ticker's act on a conversation can leave a seat on an empty prompt with its work open: an ask for the note
called off (any reason: no note within 10 min, a draft, the owner's line, another task) or a `/compact` it typed (once
the compaction took and no turn followed it). A seat that then holds an open task (not `waiting`; never the dispatcher)
and sits idle at its prompt, its input line empty, nothing queued, posted or typed for it and no line of the owner's in
the last 15 min, is told once: `[zmina] go on: restart called off, no note within 10m0s; go on with T-5 (zmina task
show T-5; your last checkpoint: zmina task checkpoint T-5).` or `[zmina] go on: your conversation was compacted; go on
with T-5 (…)` (event `go-on`). A seat that cannot be told at once (its status still busy with a background shell, a
line queued or posted to it, a draft, the owner's talk) is owed the line, kept as the role's `go_on_due` in `state.json`,
and told at a later beat once it can; the debt is dropped (event `go-on-void`) once a turn ends after the act (the seat
went on: a line that waited, the background work's end), its tasks are no longer open there, its conversation changed or
it goes down. The line is bound to that conversation and to the tasks it names: every beat and delivery pass checks it
before it goes, and one whose conversation changed, whose tasks are all done, waiting or handed on, or whose seat went on
by other work before it went (a turn ended since it was queued: a line sent at once, the owner's) is dropped with its
card, from the queue or the failed list (event `go-on-retired`); one whose tasks are partly closed is written anew for
those still open (event `go-on-renewed`). Only what is established drops the line, the debt or the tracking: zmina put
the seat down or tmux answered that its process is not running, another conversation registered, the ledger read whole.
A look that tells nothing (tmux does not answer, the registry, the transcript or the ledger does not read, the process
has not written its entry yet) keeps them as they are for the next look; an act whose end finds the conversation not to
be read still owes the line, bound to the conversation the next look reads. Kept as the role's `go_on` in `state.json`: a seat that
took it, ended that turn with the task still open and sat plainly idle 10 min, no turn after it, is told to the
dispatcher once: `<role>: holds T-5 open and sat idle 10m after zmina told it to go on (<why>); look at it: zmina
--crew <crew> peek <role>` (event `stalled`), counting turns only from the line's delivery. A later turn, the task
waiting or closed, another conversation, a draft in its input line or a held plan say nothing.

What the ticker does once a restart's down is over (item 7, and restart_done after a task):

- **Hand-out first.** The line that says why (`[zmina] restarted fresh: …`) and each task's packet are queued before
  the fresh session is started, at the head of the role's queue, in that order and then the tasks' order; what was queued
  for the role while it was down comes after them, in its order (a line the old session was posted and never showed is
  among that). The start's own save of the state therefore has them: a zmina that dies right after the start leaves a
  session with its context in its queue, never one with only its boot. The `restarted` event is logged once the start
  went through, as before. A task the role holds that is `waiting` gets no packet (on any fresh start that hands tasks:
  restart, `up`, a crash reopen, `rotation retry`): the line names it, `Waiting, no packet: T-7; zmina task show <id>
  once one is open again.`, a packet of it still in the role's queue or failed lines from before it waited is taken out,
  out of a failed doorbell too, whose other lines stay (its card closed as dropped; the task is left as it is), and the rotation does not wait for its acceptance.
- **One restart line.** A restart line is never queued beside another: one of an earlier hand-out that the role never took
  (a crash loop of a role that does not boot, `zmina up` after `zmina down`) is taken out, its card closed as dropped, and the
  newest goes in. A hand-out by a command or a reopen (not the ticker's restart, which made its room first) queues its line only
  while the queue has room for it (20 lines); the packets are queued all the same.
- **No room, no restart.** The restart needs room in the role's queue for its line and a packet per task (the bound
  of 20 lines): without it the restart is not begun, before the old session is put down (`restart-failed` in the log,
  asked again after 30 min). Lines that come while the role is down are never dropped for it: the hand-out goes in
  ahead of them whatever their number.
- **A fresh start that fails** (tmux, a directory that is gone, a task that cannot be read) takes those lines out of
  the queue again (their cards closed as dropped) and starts the role once more on the conversation it was on, in the
  directory it ran in; a directory that is gone since (a task's worktree) counts as that start failing, since the
  conversation is found by the directory and no pane is started in another place. The older packets of these tasks
  that waited in a queue are dropped only once the role runs on the new ones. That restart is then given up for the
  conversation as one called off for want of a note is (`restart-off`; not asked again in it, `context_max` trims it),
  the task deliveries are put back as they were, and the dispatcher hears once that the fresh start failed and the role
  is back on its conversation. The exception: a beat that died after the hand-out and before the start is finished by a
  later one, which finds the renewed deliveries and puts those back, not the originals.
- **That start fails too.** The role stays down and is not held, so that a role with `keep: always` (or one `reconcile: restart` wants up) is opened again
  by the ticker as after a crash; the dispatcher hears it once, with the `up … --task … --fresh` that starts it by
  hand (the ticker's own "down, has not taken" hint for the tasks is not said besides). The restart is given up for the
  conversation here too, so a role opened again on it (`resume: always`, or by hand) is not asked for its note and
  restarted at once, round after round; a fresh conversation is another one. The packets stay in its queue for whichever
  start comes next (the beat retires a packet whose task the role no longer holds); the line that says "restarted
  fresh" does not, since the next start may resume. A copy of a role (`dev#2`) is forgotten as any copy that goes down.

