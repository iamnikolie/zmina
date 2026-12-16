## Rotations — the record of a restart

Each fresh restart the ticker makes (`restart_at`, `restart_idle`, `restart_done`; The ticker, item 7; Restart) is a
**rotation**: one record from the moment the role's note is durable to the answer to "did the fresh conversation get
what it needs". Every other way zmina changes a role's conversation has one too (Other rotations below). It is a report and nothing more: no restart reads it but to count (a role restarted for `restart_at` 5 times on one task within 4h is told to the owner once, as a look on his todo with the count, how often, the context and the likely cause: it starts big and rereads the same docs; event `restart-churn`), a record that cannot be written or is gone changes
no restart and no delivery (a `rotation-failed` event says so, once a day for a role), and `rotations/` can be removed at
any time. It is not a field of `state.json`.

- **The file.** `rotations/<role>.jsonl` next to the crew file (a copy is `rotations/dev#2.jsonl`, as in `delivery/`),
  append-only, one line a step, folded by id over its newest 1 MiB; a line that does not read is left out, and a rotation a
  record shows under another role's name is not that role's. Steps: `prepared` (written before the role is put down:
  `kind`, `why`, `from` — the conversation it was on: runtime, session, directory, context —, the artifacts checked
  durable, each held task's checkpoint or, after a task was done, that task's result, and `asked_at`), `switching` (the
  claim of the down; none for a pane that was dead), `started` (the fresh session runs; the lines queued for it),
  `evidence`, `closed`. A role asked for its note and called off was never rotated: no record. The shift appends under the
  state lock; what the role itself did is appended by its own commands without it, one line a write, only while a
  rotation waits for it and only by the fresh session (a command of the old conversation, the owner's shell or another
  role is no evidence).
- **Evidence.** `hook-start` (its SessionStart hook, `pending --brief`, ran), `boot` (a turn of the fresh session ended:
  the boot turn is really over, never the `boot_grace` that lets a line go), `shown` (the restart line was seen in the
  conversation, typed and landed, or its doorbell's text fetched), `accepted` (`zmina task accept` of a task of the
  rotation, in the fresh session), `note-fetched` (the role ran `zmina task checkpoint <id>` or `task show <id>` with its
  own `ZMINA_ROLE`: a command that names no role, a tool of a session with none included, is not evidence of the role
  having read it).
- **Confirmed** is: with tasks, `boot` and every task still held `accepted`; with none (after a task was done, or the
  tasks are gone), `boot` and `shown`. `hook-start` and `note-fetched` are reported when there and never waited for: a
  role may read the note file itself.
- **Outcome**, once. `rebuilt`: a fresh conversation that confirmed, naming what (`boot, T-5 packet accepted, T-5 note
  fetched`). `resumed`: the same conversation goes on: the down could not begin, the restart was not begun, its fresh
  start failed and the role is back on its old one (the restart's own note, which names the rotation, tells that), or the
  role runs its old conversation again (a command started it on that, after the restart died). `lost`: a fresh
  conversation with nothing confirmed, or no session; it carries the way back to the old conversation, `zmina down <role>
  --clear && zmina up <role> --resume=<old session>`, with `--dir=<where it ran>` when that is not the role's own dir (the
  `up` alone when the role is down). `rebuilt` by the beat carries it too (`rotation show`; not a trim's, nor one recorded
  before). The first line of a restart (the ticker's, `restart --fresh`, keep: always after a crash; on `restart --fresh` a
  role holding nothing gets that line alone) and of a fresh `up` that hands tasks ends with it, `The conversation before: …`, when the old
  conversation is known (it stays on disk). A rotation lost whose
  conversation then accepts every task it was handed stays lost and shows as `lost → rebuilt (late)`; nobody is told again.
- **The beat closes it**, once, from what the state and the files show; a role at work (busy) is never timed out. Lost:
  - no boot turn over by `boot_grace` and 5 min after the start (and 5 min after its restart line was shown), the line
    not still waiting in the queue, or posted or typed and not seen yet (the API error of its last turn is named when the
    hook recorded one);
  - booted and idle 10 min with its restart line never shown to it, while it is not waiting to be delivered (a line in a
    doorbell it did not fetch says so);
  - booted, its context shown, and idle 10 min without accepting what it was handed;
  - its session ended, changed or was started again before it confirmed; a role put down or to sleep by a command
    meanwhile (`zmina down`, `zmina sleep`) closes it lost with `the role was put down before it confirmed`, and nobody
    is told: told, the dispatcher would start the role again;
  - for a down that no restart finished, no session past the stale-down limit.
  Resumed when the role was never put down, or runs its old conversation again. A rotation of a role that is not in the
  crew any more closes lost without a way back or a note. A rotation still open 15 min after its start is told to the
  dispatcher once and stays open. A rotation closes when a newer one puts the role down (not when the newer one is merely
  begun: a down that fails changes nothing): rebuilt, "before it accepted its tasks", if it had booted and been shown its
  context, else lost; no way back, no note. The beat that finds a start its dead process did not note records it, from the
  time the state has for it.
- **What is said.** One `rotation` event at each close: `<outcome> <id>: <why>; <what confirmed it, or the reason>`;
  the `restarted` event stays as it was (`usage` counts it). The dispatcher hears `lost` once, with the way back, and
  a rotation open 15 min; `rebuilt`, `resumed` and a rotation closed by a newer one are silent. A fresh start that fails is
  told by the restart's note as before (with `; rotation <id>`): no second note. A task a rotation handed out, while that
  rotation is open (and can still close: its record can be written to, and it is under 25 min old) or lost and told, gets no
  "has no acceptance after 5 min" alert besides: the rotation says it. Otherwise that alert is told as on any crew.
- **Looking.** `zmina sys rotation ls [role] [--json] [-n 10]` lists the crew's, or one role's, newest first (id, role,
  kind, when, where it stands, then why and what confirmed it or why not; `-n 0` all). `zmina sys rotation show <role|id>
  [--json]` is one whole: a role's newest, or the one with that id, with each step's time, the evidence, how it closed
  and the way back; for a role of the crew that was never rotated it says `no rotations for <role>`. Neither writes; `abort` and `retry` (Recovery) change the role. Elsewhere the record is looked at and never written: `zmina ls` (a rotation in flight after the role's status; `--wide` and `ls <role>`: `last rotation: …`; `--json`: `rotation`), the cockpit (the same field in `/api/state`; a session card's tooltip names a rotation in flight), `zmina usage` (the restarts' outcomes) and `zmina doctor` (a rotation open for over an hour). A look reads the end of the role's record once, as the beat does.
- **Other rotations.** The `kind` says how the conversation was changed under zmina's hand; each opens a record with the
  conversation the role was on (`from`) and closes once:
  - `manual` (`zmina restart`) and `own_restart` (a role's restart of itself, from its own session): the record is opened
    once the down begun, so a restart refused for a draft or a dialog leaves none. On a conversation the role goes on
    with (`--continue`, `resume: always`, a role's own restart, which does by default) the rotation closes `resumed` when
    the start went through, and nothing is handed. On a fresh conversation the tasks the role holds are handed (the line that
    says why and a packet each, at the head of its queue, as the ticker's restart does), and the beat follows it as it does a
    restart's: `rebuilt` on the boot and every task accepted, `lost` when not. A role that holds none is confirmed by its
    boot alone, no line having been queued. A start that fails closes it `lost` with the way back, the role being down and
    held as it always was; the command's error is the news, the dispatcher is not told besides.
  - `up`: `zmina up` of a role that holds tasks, started fresh; the same hand-out and follow-up. No record for a start that
    resumes or of a role that holds none.
  - `crash`: the ticker's start of a `keep: always` role, or with `reconcile: restart` a seat holding an open task, whose session ended
    (5 min after its start, `started again (keep: always)`, `(holds T-5)`). On its conversation (`resume: always`) it closes `resumed`; fresh, it hands the tasks the role holds
    again and follows it. A role that never ran has no conversation to name, and no record; a task it holds is handed all the
    same. A reopen is told by the ticker's own notes (ended, started again, dies on boot): its rotation closes lost without a
    note of its own when its session ended again before it confirmed, and a role that holds nothing is never told of one. A
    hand-out that fails is told to the dispatcher once (`it started fresh, but handing its tasks to it failed: …`),
    with `zmina sys rotation retry <role>`; the rotation is lost at once.
  - `compact` and `clear`: what `context_max` types. The record opens before the command is typed (its `why` is the size)
    and closes where the trim sees what came of it: a compaction written after it, or a conversation other than the one it was
    typed into. `compact` closes `resumed` (the conversation went on, summarised); `clear` closes `rebuilt`, naming the new
    conversation (Claude's session, Codex's new thread), and its boot line is not waited for. A trim nothing shows of for 30
    min closes `resumed`, "nothing changed" (`trim-unseen` in the log); one the trim never settled (the role not between turns
    again) is closed by the beat when it is 1 h old. Neither is ever told to the dispatcher. A restart that puts the role down
    closes an open one `resumed`, "superseded". They are not what `abort` and `retry` act on, and their evidence is not taken
    from a restart's.
- **Recovery.** Both run under the state lock, from the owner's shell or any session but the role's own (a command in the role's
  own session would be ended by putting it down).
  - `zmina sys rotation abort <role> [--clear] [--force]` puts the role back on the conversation its newest rotation (not a
    compact) took it from, for a rotation that is open or lost: the role is put down (`--clear` drops a draft or closes a
    dialog first, as `down` does) and started with `--resume=<that conversation>` in the directory it ran in, the rotation
    closes `resumed` ("aborted by <who>") and the restart is given up for the conversation as one whose fresh start failed is
    (`restart-off`: it is not rotated again in it, `context_max` trims it). A rotation lost that closed already stays lost;
    either gets a line of evidence, `aborted`, which `rotation ls` shows for a lost one as `lost → back on its old
    conversation (aborted)`. It leaves the old conversation as the restart's own way back does: the lines the rotation's
    hand-out left in the role's queue and the fresh session was never shown (its restart line, the packets of its tasks; a line
    posted or typed to the fresh session and unshown is given back to the queue by the start and goes too) are taken out, their
    cards closed as dropped, and the deliveries the hand-out renewed are put back as the hand-out found them (the record keeps
    them, `before`): a task the old conversation had accepted is accepted again, not left bound to a session that is gone. A
    record that kept none (an older one) has the delivery re-bound to the old conversation, queued and not sent and not
    accepted, so that nothing is claimed of it and no acceptance alert is told about the wrong conversation. What it discards
    is the fresh conversation's place in the role, never its transcript, which stays on disk (it touches no git state: no
    worktree, branch or file, so there is nothing for it to keep first): when that conversation shows
    work (it accepted a task of the rotation, also late, or it has run over 30 min) the abort refuses without `--force`, and
    the refusal and the success name the conversation being left and the command that comes back to it
    (`zmina down <role> --clear && zmina up <role> --resume=<id>`). It refuses, changing nothing, when the role has no
    rotation or its newest one closed `rebuilt` or `resumed`; when no old conversation is recorded, it is of another runtime
    or home, its transcript is gone (a Claude conversation not under the crew's namespace; it names `zmina up <role>
    --fresh`) or the directory it ran in is; when a down of the role is under way (a restart still finishing it: abort again
    once it ends, a stale one the ticker clears); when the role runs the old conversation already. The old process is never
    killed under another command's down: one role never has two downs. The down it begins is saved as a pending abort: a
    command that dies during the wait is finished by the ticker after 75 s, the role left down and not held (a `keep: always`
    role is opened again) and the dispatcher told once, with the command that starts it on the old conversation.
  - `zmina sys rotation retry <role>` hands a rotation's context to the session the role runs now, for an open rotation or a
    lost one that handed something (not a compact): the packet of each task it handed that the role still holds, and the
    restart line, at the head of its queue. A line is handed only when it is nowhere on record: not in the queue, not typed
    to it and not landed, not posted and not shown (alone, in a joined post or a doorbell), not among its failed lines (which
    may have reached the role: `zmina lines retry` decides those), and a task the role accepted in this session or no longer
    holds is left. It refuses a rotation that was aborted, and a role that runs the old conversation. The restart line it queues names only the tasks the role still holds; it replaces a restart line of an earlier hand-out that still waits (never two). It says a line per task (`T-1: its packet is queued again`, `T-1: left, its packet is already in its
    queue`) and does nothing, with no error, when everything is on record; a role that is down has no session to hand to and
    the error says so. A retry notes `retried` in the record and logs `rotation-retry`; it tells no one, and the rotation, if
    it was lost, shows `lost → rebuilt (late)` once the role accepts.
- **Retention.** The daily pass removes a role's file once nothing was written to it for the retention span, and sets
  one past 1 MiB aside as `<role>.jsonl.old` once its newest rotation is closed, replacing the file an earlier pass set
  aside (a file is never rewritten: the role's commands append without the lock); `zmina sys retention --dry-run` names each
  file and says when a set-aside file would replace one that was kept.
- **Cost.** The beat lists `rotations/` once, reads the last few KiB of a record (more only while a rotation in them may
  be open), and a record once a beat.

