## Gotchas

- Two crews side by side: put the second one in its own config (`~/.zmina/ops/crew.yaml`, so its own
  state) and call it with `--config ops`; it is named `ops` (tmux -L zmina-ops, its own ticker, prefix
  `ops-`) unless its file says otherwise. Two crew files that end up with the same name share one
  tmux server: `doctor` says so.
- A command line zmina refuses (a flag the command has not, a flag with no value, a wrong number of words) fails exit 1 with
  cobra's words and then how the command is used, on the one line: `Error: unknown flag: --state for zmina task set; usage:
  zmina task set <id> [state] [flags]; flags: --budget, --check, ..., --note, --on, --role`. A command with many flags names the
  first ones (`zmina <command> --help` lists all), a group of commands its commands; a refusal in a command's own words is left as it is.
- Roles inherit nothing from the session that ran `zmina up`: its session variables are dropped, so
  a role started by the dispatcher is not its child.
- Typing into a prompt is at-least-once: a line typed just before a crash may be typed again. The
  owner typing in an attached role at the same second gets the line mixed into theirs (a posted line is not).
- Roles run with the owner's permissions and credentials. tmux sessions and worktrees separate work,
  not trust.
- A role whose `dir` was never trusted stops at Claude Code's trust prompt: `zmina peek` shows it,
  `zmina keys <role> Enter` answers it (check the `❯` sits on "Yes" first: the default may be "No, exit"). A
  kit role in its own `dir:` and a task worktree zmina made are answered by the ticker.
- A worktree has no untracked build state: `node_modules`, `.env` files and the like are not in it;
  install or copy them there. A deploy script that builds a fixed checkout path ignores the
  worktree: point it at the worktree, or ship from the repo after the merge.
- `dev#2` is a plain word in zsh unless `extended_glob` is on; quote it (`'dev#2'`) to be safe.
  Raw tmux targets are `=name` / `=name:` and need quotes in zsh. zmina itself aims every command at
  the first window's first pane, where claude runs: windows the owner opens while attached do not
  confuse it, close as usual when left, and are killed with the role.
- A queued line tmux refuses, with nothing of it left in the input line, is tried three times, at least 55 s apart
  (event `type-failed`), then moves to the failed list, so it never blocks the lines after it: `zmina lines ls`,
  `lines retry`. One that may have reached the pane goes there at once and is not retried without `--unclear`.
- Nothing here keeps the machine awake: while it sleeps, the roles are paused, not gone, and a
  schedule that came due runs once on the first beat after waking.

A queued role delivery failure immediately queues a dispatcher health note with the role, related task IDs and reason, even while delivery retries remain. Inspect `zmina lines ls` to recover the line.

Task handoffs from `up --task` queue only a short packet locator. The immutable JSON under `<crew>/handoffs/T-n/<content-hash>.json` preserves the full request, latest Note and checkout metadata; read it before working. Multiline task bodies never pass through terminal input. The packet tells the worker how to report: save the result with `zmina task result T-n --file <json>` (that notifies the dispatcher with the gist and the command that shows it), and no message of the worker's own about the result besides: it would reach the dispatcher as a second line with its own ack.

### Role-shaped handoffs

`zmina task handoff T-1 [--json]` renders the current task, including its latest Note, with its assigned role's shape. `up --task`, task reassignment (`task set --role`), `task handoff --queue` and `later take` queue this packet's short locator; for a role that is up, booted and between turns it is posted as the command ends, else with the beat. Reading the packet does not accept the task or authorize publication.

Configure a crew default or replace it per role (copies inherit the role shape):
```yaml
handoff:
  sections:
    - name: summary
      guidance: Brief current state
    - name: next_step
      guidance: The next concrete action
roles:
  designer:
    handoff:
      sections:
        - name: decisions
          guidance: Chosen direction and why
        - name: open_questions
          guidance: Questions for the owner
```
Without configuration, sections are `summary`, `done`, `remaining`, `open_questions`, `artifacts`, `next_step`. Use 1–32 unique lowercase section names (a letter, then letters, digits, `_`, `-`; 48 at most); guidance at most 1000 bytes. No development-specific fields are required. The packet includes a request for checkpoint/results in this shape. `seat set <role> 'handoff={sections: [{name: summary, guidance: Brief state}]}'` edits a role's shape; `handoff=` removes the override.

Dispatcher health notices are coalesced with counts. New idle/busy notices are revalidated against the same runtime session/status and current task assignment immediately before delivery; resolved conditions are logged and omitted. Legacy strings remain readable. Repeated pending signals also display their observation count; owner requests are not expired.

For a worker's repeated conclusion use `zmina send dispatcher --key T-1/direction 'Direction ready'` (old name `zmina report <text> --key <key>`, same output; `--key` takes neither `--if-up`, `--from` nor `--task`). The source is the calling role (`ZMINA_ROLE`, else `hand`); an identical source/key/body increments a durable count without another notification, including after delivery. Changed content notifies once, at once when the dispatcher can take it, else with the beat. `report ls [--json]` shows counts; `report drop <key> [--source role]` removes one record. At 1024 keys new reports fail visibly until old keys are explicitly removed. This typed report path does not reinterpret arbitrary owner commands or silently discard task requests.

`zmina restart <role>` ends and starts a role using the configured resume policy (including `resume: always`); it is not an unconditional context reset. `restart <role> --fresh` forces a new conversation; `restart <role> --continue` requires and resumes its last known conversation. The two flags are mutually exclusive. `--clear` still controls only draft/dialog clearing before shutdown.

### Task results

A scheduled task (`by: schedule`) finished as done without a note sends no closure signal; its ledger and log remain.

`zmina task result T-1 --file result.json` saves a worker-authored JSON object mapping every section in the role's handoff shape to a string (use "unknown" when needed; unknown names are rejected: the refusal names every unknown and every missing section at once and lists the role's sections in order, as `unknown section "criteria"; missing "done", "artifacts"; the sections are: summary, done, artifacts`). `--file -` reads stdin, at most 1 MiB. `task done T-1 --result result.json` saves before closing. Same role/shape/content reuses the revision and original timestamp; changes create a new immutable file under `<crew>/results/T-1/<revision>.json`. No commit/test fields are imposed on non-developer roles.

`task new`, `ls`, `show`, `set`, `done`, `accept`, `checkpoint` and `result` end their `--help` with working examples (`T-1`,
`alex` as placeholders), the forms roles got wrong most: `task set T-1 waiting --on alex` (the state is the word after
the id; there is no `--state`), `task done T-1` (the id only; the report is `task result`; `--verdict` is for a review
task zmina made), and for `task checkpoint` and `task result` the JSON skeleton with one string for each section of the
role's handoff shape (`zmina task handoff T-1 --json` shows it; the default one is above). A test runs each example line
through its command's parser.

Read the latest with `task result T-1 [--full] [--json]`, or a previous `--revision <hash>` (the hash or its first 8
or more hex digits, as long as one record starts so among the task's own and those of the task its current one was
carried from — a start two of them share is refused, never answered from the other task): the summary section
whole (the first section when the shape has none), the others clipped to a line; `--full` every section whole. A
clipped view ends with the command for the same revision whole, crew included:
`full: zmina --crew '<crew file>' task result T-1 --revision <12 hex> --full` (`checkpoint` the same; longer
than 12 when another record starts the same). `task show` and the cockpit task sheet show the latest result as worker-reported, not as independently verified or deployed, with zmina's marks of what it checked of it (Marks, below). Missing/invalid records are explicit. Each revision queues one dispatcher notification, the gist and the pointer to that revision:
`dev: T-1 result ready (worker-reported): <the summary's first sentence> (zmina task result T-1 --revision <12 hex>)`
(longer when another revision of the task starts the same); two revisions whose summaries start alike are two
notices, and each command opens its own revision, not the latest; the notice is an FYI line, with no ack, and is left out when the role's own line about the task says it (FYI lines, above); the ticker reconciles record files after a crash independently of task state or event-log retention. Legacy tasks and tasks without criteria can still close without a result; with criteria `task done` needs one (Tasks, What done means). This does not send Telegram or authorize push/publish/deploy/merge.

**Marks: checked and claimed.** A role's words in a result cost it nothing; a commit, a file and an exit status do. When a result
or checkpoint becomes the task's, zmina reads its text, with no model, for the facts it can check, checks them, and keeps the marks
on the task's reference to the record (`result.marks`, `checkpoint.marks`; a task file without them reads as before). Each mark is
one of `checked` (zmina saw it so, and says how), `refuted` (it looked and found otherwise), `claimed` (the worker's word only, and
why zmina could not back it), `not-addressed`, `met-by-check` and `stale` (criteria). What is read and how:
- a commit: 7 to 40 lowercase hex digits with a digit and a letter in them. git in the task's repo says whether it is on the task's
  branch (checked; from before the task's fork it says so: not this task's work), in the repo but not on the branch (refuted), or no
  commit at all (refuted, only on a line that calls it a commit: other hex, a record's revision or a packet id, is no claim). A task
  with no branch: in the repo is all it says. git that cannot tell (an ambiguous id, no repo) leaves it claimed.
- a path: a word with a slash that is no URL or placeholder, a line reference (`:12-30`) or anchor (`#Heading`) cut off. A relative
  one is looked for in the task's worktree. There: checked. Not there: refuted when it looks like a file (an extension, or a start of
  `/`, `./`, `../`, `~/`), and left out otherwise, since a slash also joins words (accept/reject, a branch name). A worktree that is
  gone leaves it claimed. On macOS a path in a place the system asks the owner's leave to read (`~/Documents`, `~/Desktop`,
  `~/Downloads`, `~/Pictures`, `~/Movies`, `~/Music`, iCloud Drive and `~/Library/CloudStorage`, `/Volumes`), named or reached
  from a worktree there, through a link at any step of it or in another letter case, is never looked at (each step is checked before it is looked at, and a link is read, not followed): claimed, `could not tell: … zmina does not look there`. Each look would ask him again.
- a sentence that says tests, a lint or a build pass (and says no failure): claimed, the worker's word. A sentence ends at `!`,
  `?`, `;`, a line's end, or a period that ends a word before a space, so `go test ./...`, `claim_test.go` and `v1.2` stay whole. The
  done check the task was closed on backs it (checked) only when all the sentence says is that the check's whole command passed:
  the command's exact text (alone or in backticks; its spacing is part of it, cut at its ends only of what `/bin/sh -c` skips
  there, a space, a tab or a newline, so a no-break or other Unicode space at its end is a byte of its last word; and the sentence
  is its exact text too, trimmed at its ends only, so a sentence spaced otherwise than the command, two spaces for one, a tab or a
  no-break space, or one without the command's edge Unicode space, names another command and is not backed), then `pass`, `passes`, `passed`, `succeeds`, `succeeded`, `is clean`,
  `is green`, `exits 0`, `exited 0`, `exits with 0`, `exited with 0` or `returns 0`, and a full stop at most (`make test passes`
  under `make test`; not `make test-fast passed`, not `make test and lint are clean`, not `integration tests pass`): a check that
  passed says its command exited 0, not what it covers, and zmina does not read what it runs. Any other sentence stays claimed,
  its line naming the check that did not back it. A check that found nothing backs nothing. The sentence is kept whole and judged
  whole; it is clipped, and its whitespace read as one, only when shown. A sentence's mark saved by a zmina that read its runs of
  whitespace as one (no `exact` in it) stays claimed: what command it named is not known, so no check backs it.
- each criterion of the task, for a result only: claimed when the result names it (its number at a line's start, "criterion N", or
  the start of its words), not-addressed when it does not. A criterion is met-by-check only when its words say that and only that
  of the done check's own command, as a sentence above (`make test passes`; not `make test passes and the audit is approved`), and
  that check passed; any other criterion stays claimed however the result says it holds. A criterion's mark is of all the words it
  was saved against, kept whole (clipped only when shown): shown, it is laid on the criterion with those words now (its number is
  where they moved to); one whose words are no longer a criterion is `stale` (`no longer a criterion of the task`), and a criterion
  set after the result was saved is not-addressed (`set after the result was saved`), so the check never meets an old criterion's
  words through a new one's place.
- the done check itself is not read off the text: a check that passed is a fact of its own, `checked: done check <command> · zmina
  ran it on the close: exit 0 at <commit>`. `task show` says what ran and how it ended (`checked:` / `unchecked:` / `check could
  not run:`), from the task.

Left as claimed because zmina cannot check it without a model: whether the work is right or does what was asked; what the done
check's command covers; prose claims (fixed, works, deployed, merged, the owner agreed); whether a criterion's substance holds;
numbers, timings and URLs. Nothing is refused for a claim, and saving never fails on a mark: a claim stays a claim, shown as one.
At most 16 commits, 24 paths and 8 test sentences of a record are marked, and zmina asks git of at most 32 hex words and the
file system of at most 64 paths per record, a miss counted as a hit. It asks them before it takes the crew's state lock, of the task
as it is then, and keeps those marks when, under the lock, the task names the same repo, worktree, branch, fork, criteria and
sections; else it asks again there, within the same bounds. The same text saved again is marked anew (a commit it
names may exist now) and the task takes the new marks.

Where they show: `task show` prints them under the result and checkpoint line (`marks: <tally> · …`, then one line each, worst
first: refuted, not addressed, claimed, then what holds; ten, then `--full` for all), and `task result|checkpoint T-1` under the
record when it is the task's current one; the done check's pass is laid over them when they are shown. The handoff packet carries
them in its task (`task.result.marks`, `task.checkpoint.marks`) with a line of its instructions that says so; a packet of a task
whose records have none is as it was. The review task zmina makes on a close marks the author's result anew (git and the file system
then, the done check of the close) and its text lists what zmina did not see itself, worst first, up to 12, and none of what holds.

A role that closes a task (`task done` / `task drop`, `$ZMINA_ROLE` set, not the dispatcher) tells the dispatcher too,
with its note: `dev: T-1 done: <note> (zmina task show T-1)` (`, no note` without one) — unless a result of the same
assignment (saved since its packet was accepted, else since the task was made) told it already. The task keeps who
closed it, when and with what note (`closed`, cleared when it is reopened); the ticker reconciles a closure the
queue lost, once each. Closed by the owner's hand or by the dispatcher, or by a zmina that kept no closure: no signal.

**A dropped task.** Dropping an open or waiting task (`task drop`, here or by a lead's close from another node) takes the
lines of its packet that still wait out of every queue and failed list (a `withdrawn` event), so a seat started for it never
begins on it, and is told nothing. A seat that has it (its packet was submitted or accepted, or is on its way to the seat's
live conversation) and is up on that conversation is told once, as a line it acks: `[zmina] T-1 is dropped by dispatcher:
<note>. Stop work on it at a safe point and leave its worktree as it is; …`; nothing interrupts its turn, and the dropper
reads `zmina: dev is told T-1 is dropped` on stderr. A drop of a dropped task, or one the seat made itself, tells nothing.
While it is dropped, `task done`, `task set <id> done` and `task result` are refused with who dropped it, when and why, from
anyone, `--force` too: no check runs and no review is made; `task accept` of its packet says it is dropped, and `task handoff
--queue` refuses it. Reopened (`task set <id> open`, here or by the lead from another node), it is handed to its seat again as a
task given to it is, and work goes on as before; the seat that was working it (any copy of its role) does not reopen it: the
owner, the dispatcher or whoever filed it does. The line to the seat goes past a full queue: nothing would say it again once
the queue had room. A drop zmina makes itself (a verify task past its wait, the tasks of a move's take cut short) does the
same.

**Late reports.** Each hand-out of a task is numbered: its delivery has a `gen`, 1 the first time it is handed to a role
and one more for every new delivery (a packet that changed, a role started since, another role, the hand-out of a
restart, of `up` and of the reopen of a `keep: always` role, `rotation retry`). A delivery that a failed fresh start or
`rotation abort` puts back puts its number back, and a number is not given again to another session's, nor to one a late
report was told under. A task file from before it has none, and nothing is checked of it until its next hand-out. The
session that holds a hand-out is the one its line was submitted to (`delivery.session`), before that the role's live one.
A role (`$ZMINA_ROLE`, the dispatcher aside) that saves a result or checkpoint of a task, or closes or parks it, is held
to that: it must be the task's own role (a copy is not its base) and, where its conversation (`CLAUDE_CODE_SESSION_ID`,
`CODEX_THREAD_ID`) and the hand-out's are both known, the same one. A Codex role's conversation is its thread even when
its tool also carries a Claude session (a shared daemon started from a Claude session's tool keeps that session in its
environment); any other's is its Claude session first. The task's own role is held to it for any change of
the task; another role only for what reports or ends the work as the worker does, so a note or another field set on
someone else's task is as it always was. The owner's hand and the dispatcher are not held (a tool with no `$ZMINA_ROLE` whose
`$CODEX_THREAD_ID` is a Codex seat's live thread is that seat, not the hand, and one whose thread no seat runs is `codex-thread`, held like a role,
where the crew has a seat on the shared daemon). A session of the task's role
that is the role's live one (the registry's) holds the hand-out by definition: when the conversation changed under the
running role (its own `/clear`, one in its pane, a `/resume`) its first report moves the delivery to the new
conversation, as one `rebound` event and no note, with the hand-out, its number and its acceptance as they were, and
the conversation it left is late from then on; a live session that cannot be read leaves the delivery's the one that
counts. A report that is not the hand-out's (the old session of a restarted role, a previous holder after `task set
--role`, a background agent of the old conversation, another role's) is a late report. A result or checkpoint is saved
as a revision of the record (`task result T-1 --revision <hash>` reads it) and is not the task's; a close, a park or a
change is refused; nothing else of the task moves, `updated` included, so the new hand-out is accepted as it was. The
command says why, which hand-out is current and what to do: `T-1: late report: this is not the session dev runs now
(hand-out 3, to dev, made 14:02); kept as result revision <12 hex>, not the task's result, and the task is unchanged;
stop reporting on T-1 from this session; …`, and exits 5; `task done --result` stops at the result. Each late report is
a `late-report` event and an entry in the task's `late` list (the newest 20; `task show` prints the last 5, `--full`
all). The dispatcher hears one FYI note for each session on a hand-out, however often that session reports again (it
names `task handoff <id> --queue`, which hands the task to the live session, for a session that should hold it), and a
role that never held the task is not said to have; a late revision gets no result-ready notice and is listed as late in
the recovery pack. If the session that holds the task saves the same content afterwards it is the task's result: the
dispatcher is told then, and the late entry says it was taken. A late `task done` is refused before its check runs. A
role with nothing in its environment to tell it by (no session id: a typed role) passes on its role alone, and the
closing it makes says `unbound` in `closed`; `--handoff <packet id>` (the id of its packet line, as `task accept` takes
it) on `task result`, `checkpoint`, `done`, `drop`, `set` and `park` binds it to a packet instead, and an owner's hand
that names one is held to it too. A packet id is the same when an unchanged task is handed out again: it tells one state
of the task from another, not one session from another, so where both sessions are known they decide. `closed.gen` is
the hand-out the task was closed under and `result.gen` the one a result was saved under. It is a check of who calls,
from the caller's environment and the task file, as the role itself is: it keeps a stale session from doing harm by
mistake, it is not a wall. One place passes by design: a hand-out not yet submitted to a session, while the role's live
session cannot be read, passes any session of the role, so a stale session's report in a boot window is not told from the
fresh one's. A Codex sub-agent's thread has an id of its own, which zmina does not follow to the role's thread: when the
role's live thread is known, a report carrying the child's id is told late.

### Task conversation memory

Task JSON optionally retains `conversations`: node/crew/config path, role or copy, runtime and namespace/home, session ID, cwd, last observed work and context evidence. The ticker/down records references only after observed runtime work; releasing a copy does not remove its task history. These are locators, not transcript backups; files must still exist in the runtime.

`zmina up <role> --task T-1` now chooses a compatible task conversation by default, otherwise starts fresh with the current packet, and prints which mode was selected. Compatibility requires the same node, crew/config, base role (copies allowed), runtime/home and cwd, and no other instance of the role up on it now: the conversation that instance's process registered, or, before it registers, the one this command resumed it on, its last one and those of the tasks it holds. Such a conversation is passed over, so a reopened task does not start a second process on it (`fresh (its conversation runs at dev#2)`; `--continue` names where it runs); a start on an explicit `--resume=<id>` is not checked, and an instance started on one by another command is seen only once it registers. Node is optional when mesh is unconfigured; unknown identities remain scoped to the exact local crew path. `--continue` requires a compatible reference and fails with a `--fresh` recovery command if none exists; `--fresh` forces a new conversation without deleting old references. `--resume=<id>` remains an explicit caller-selected override. `--fresh`, `--continue`, `--resume` are mutually exclusive. Without `--task`, `--continue` means the role's last known conversation. No opaque runtime data is copied across nodes or Claude/Codex.

### Dispatcher recovery

`zmina sys context pack [dispatcher] [--json]` renders a deterministic projection of current tasks/notes, pending asks, parked work, alarms, role queues/in-flight messages/failures, explicit follow-ups and unread result revisions. Packs live under `<crew>/context/dispatcher/`; each category has at most eight entries and 400 text characters per entry; follow-ups go newest first (by when recorded, then by number), so the eight are the latest promises. Counts and a full index file preserve everything beyond this preview; read referenced tasks/records and verify live state instead of treating the snapshot as authority. No model summarizes or infers missing decisions.

`zmina sys context followup add <text> [--task T-1] [--source reference]` records an unresolved promise in optional `<crew>/dispatcher.json`; `followup resolve F-1`, `followup ls [--all]` manage it. `context read T-1 [--revision hash]` marks a result read by the dispatcher, not relayed to the owner. Follow-ups/read cursors are durable source data; recovery files are disposable projections. Corrupt or future dispatcher state is reported, never overwritten by these commands.

Dispatcher boot includes a recovery locator when there is open data. Zmina-managed compaction/clear generates a pack first and restores a locator before routine notices; native session changes or a context reduction below half the last known value on two positive observations trigger opportunistic refresh on a later tick; the reduction a managed trim causes is not one (its size once the trim shows is the new baseline), so one compaction gives one recovery line. Unknown context readings leave the baseline unchanged; a rebound cancels a pending reduction. Native compaction cannot always be intercepted before it happens. A snapshot failure prevents managed trimming rather than silently discarding recorded threads. Unrecorded promises still require the dispatcher to record a follow-up or task note.

### Explicit task acceptance

Task packet locator lines include `zmina task accept T-1 --handoff <revision>`. Run it after reading the packet and verifying the current task, before doing work. Acceptance requires the exact current packet, assigned `ZMINA_ROLE`, unchanged task revision and the live runtime session to which that packet was submitted. A checkpoint saved after the hand-out is no change of revision here (the delivery keeps `body`, the packet's id without the checkpoint): the session the packet went to accepts it after saving one. A missing/superseded/session-mismatched packet gives `task handoff T-1 --queue` as the refresh path. A packet whose submission zmina has not recorded yet (its beat has not seen the line typed) is no mismatch: `task accept` asks again every second for up to 30 s, holding no lock between tries, then fails with the same words and how long it waited; a session recorded that is not the live one fails at once. A packet a live session was submitted and has not accepted, of an open task that changed since in more than its checkpoint, is handed again by the beat itself (`packet-refreshed`): a new packet queued for the same session, no refresh asked of anyone. Repeating valid acceptance is idempotent; generic busy status is not acceptance.

Optional task `delivery` fields retain queued/sent/accepted/alerted times and session/role/runtime/home binding independently of task state. `task show` and cockpit details show the handoff state. The five-minute acceptance clock starts at successful submission to a live session (`sent_at`), never at queue time. Only an open task with the current packet/session/runtime/home binding and a live idle role can raise an acceptance alert. Down, held, sleeping, stopping, busy or dialog-bound roles, waiting/closed tasks, queued packets and failed submissions raise no acceptance alert. Pending notices bind to the delivery generation and exact submitted session/time and recheck these conditions before delivery.

Acceptance-alert deduplication commits in `state.json` with the queued notice, scoped to that packet/generation/submission. The task's `alerted_at` is informational: a task write without the queue/state commit cannot suppress a lost alert. A withdrawn, undelivered notice removes its matching marker with queue removal, allowing one later valid alert; a committed, delivered alert stays deduplicated after restart. A fresh submission starts its own clock and marker scope. Legacy task/packet markers remain readable until a fresh submission supersedes them. Legacy tasks without delivery metadata are unchanged. Same accepted packet is not automatically requeued; no exactly-once work execution is claimed after a crash.

Shared Codex App Server tools may not inherit the bridge's role environment. Generated packet/acceptance commands therefore include an explicit `--crew '<path>'` and `task accept --role '<assigned-role>'`. Explicit role is allowed for an unscoped (`hand`) caller, or must match the existing caller role; it does not bypass packet/task/live-session/runtime/home checks. This is an explicit worker receipt on a trusted local account, not process authentication or owner approval. Shared runtime boot repeats the crew/role scope so commands do not silently target the default crew.

### Checkpointed release

`zmina task checkpoint T-1 --file checkpoint.json` uses exactly the role's named-section JSON shape, immutable revisions, size limit and provenance rules of `task result`. Read it with `task checkpoint T-1 [--json] [--revision hash]`; `task show` includes the latest checkpoint. Saving a checkpoint binds its validation to the current task snapshot and clears an incomplete-handoff marker.
Explicitly saving identical content after a task edit revalidates that snapshot without rewriting the immutable revision/time;
an unchanged retry is idempotent. A later task edit makes it stale again, but for one by the task's own role of only its
note and its state (`open`, `waiting`, its `--on`) made while the checkpoint was current: that keeps it current (the role
says where it stands after saving its note). Another role's, the dispatcher's or the owner's edit, or one of the title,
role, criteria, check or a result, voids it. No result notification is emitted for a checkpoint.

Idle release now queues one short locator to a file of role-shaped checkpoint requests, never multiline guidance through the terminal. Each task asks the worker to save its checkpoint and then park what remains. The existing three-minute grace and plain-idle/no-draft/no-attachment conditions stay. Missing, stale (not validated for the current task snapshot) or unreadable checkpoints mark fallback handoffs `incomplete`; release does not wait forever for a missing checkpoint once the role is safely idle. Latest references and conversation history remain on the original task and parked item. `later take` carries this provenance into the new task/packet; a checkpoint reference can name its original task, so it remains readable after task IDs change. Existing manual parking and legacy records remain readable. No checkpoint is invented from the last status sentence.

### Typed mesh reports and explicit receipts

`zmina tell <node/crew> --report-key <key> [--task T-1] [--file <file>] [--status] [text...]`
queues a durable typed report. Both endpoints require registered, explicit crews and authenticated
`reports_v2` support for new publication-addressed reports; sync directly with an upgraded peer first.
`reports_v1` remains the legacy content-addressed format. Plain `tell` stays compatible with old peers.
The existing signed envelope covers all report metadata. Capabilities and the negotiated body limit are
separately authenticated. The encoded payload must fit the negotiated limit (at most 16000 bytes);
`--file` preserves its text and never silently truncates. A local artifact path is provenance, not a promise
that another node can open it. Remote text remains data, never owner authorization or direct role dispatch.

The origin/recipient/key identify one logical report. Repeating the current content reuses its publication. A change, including a return to historical content,
creates a new increasing sequence and publication revision, with a separate content hash. Delayed retries
keep their original sequence and cannot replace a newer publication. Legacy content-addressed records stay readable. Full bodies stay in crew-local `messages/` and destination
inbox storage. `--task` attaches the immutable result/checkpoint reference when present; reports never
create tasks. `--status` may explicitly supersede an earlier status revision; ordinary reports and owner
requests stay intact. Repeated deliveries coalesce instead of adding another notification.

`zmina lines receipts` (or `zmina lines receipts ls`) and `zmina lines receipts show <id> [--revision <hash>] [--json]` (once `zmina message ls`, `message show`, `read`, `relayed` and `retry`; the old names run them) expose observations and pending
errors (`ls` lists the records that read and warns on stderr of a file that does not; one such file, or one message whose
work fails, stops nothing for the others: reconcile skips it and says so once, as a `message-skipped` event and a warning,
and `zmina doctor` names the file until it is mended or moved away; a record is written only when it changed), and the lines this crew sent with plain `tell` and their receipts (Nodes). Stages are `queued_origin`, `received`, `queued_dispatcher`, `submitted`, `read`, `relayed`.
A transport ACK alone never proves dispatcher submission or reading. Queued/submitted receipts require
committed queue state; a crash before that commit leaves confirmation pending. Source and local observation
times are separate; monotonic revision/stage ordering does not trust clock ordering between nodes.

At the destination, `zmina lines receipts read <id> [--revision <hash>]` explicitly records dispatcher consumption;
`zmina lines receipts relayed <id> [--revision <hash>]` requires read first and explicitly records relay to the owner.
Only the dispatcher or an owner terminal may record these. Neither command sends externally or claims
that the owner read it. Reading removes only that report's notification. At the origin,
`zmina lines receipts retry <id> [--revision <hash>]` creates a fresh transport envelope for the same logical revision.
Durable intents reconcile after crashes; offline envelopes remain pending. Retries cannot make receipts
for the wrong origin, recipient, revision or sequence valid. Queue pressure retains the body and its pending
notification. Typed, remote notices get a turn after three local batches, without overwriting an owner draft;
posted, they go in the same post as everything else.

For Codex seats, the structured bridge status `waiting` identifies a blocked approval/question.
A hidden input line during `busy` is normal work, not a blocked dialog. Pending blocked notices
are revalidated before dispatch and disappear when the question is answered or that session ends.

`restart` resolves and validates its continuation before stopping the role, including copies. It preserves
the explicit session ID and working directory across copy cleanup, and rechecks runtime/home scope before
starting. Restarting a copy follows the base role’s resume policy (creating a new copy still starts fresh).
`--continue` fails before teardown if the known continuation is incompatible; `--fresh` bypasses it.

Queued typed report/receipt envelopes recheck the authenticated capabilities and byte cap on the actual
delivery connection, for both push and pull and every relay hop. An unsupported/downgraded peer leaves
them pending with an envelope-specific transport error (`lines receipts show`, including `--json`); plain notes
continue to drain. Restoring support lets the same pending envelope drain without a new logical report.

Publication reports and their receipts use `[zmina-report-v2]` / wire version 2 and a separately signed
`reports_v2` capability, bound to the session challenge and byte limit. Original v1 signatures/hello stay
compatible with v1-only peers; legacy content-addressed reports and receipts still use v1. New report
creation/retry and both push/pull/relay drains require the format actually carried by each signed body.
A queued older envelope containing `content_hash` also requires v2, even under its earlier v1 prefix.
A v1-only peer never receives these publications to refuse/ACK them: they stay queued with an upgrade
reason, and drain unchanged once v2 support is authenticated. No automatic conversion to ordinary notes.

Current `pending` errors come from durable envelope diagnostics (or the destination queue), not a past
sync session. `last_sync_error` / `last_sync_error_at` in message JSON retain failed-attempt history;
while no received receipt exists, text output labels this as a historical failed sync. Once delivery is
observed, history remains in JSON without being shown as a current pending failure. Valid receipts clear
origin transport errors without waiting for ticker reconciliation; old unprefixed sync errors on already
received source records are migrated to history on read. Destination queue pressure remains current.

Mesh wire messages remain one JSON object per newline-terminated frame. Each receiver drains the whole frame before replying, independent of stream fragmentation or write buffering. Switching to a live byte tunnel preserves bytes already prefetched after its ready frame. Existing handshakes, capability signatures and connection deadlines are unchanged.

Human-readable task creation, result/checkpoint, event log and failed-queue timestamps use the local timezone of the CLI process. Stored timestamps and JSON output retain their original offsets.

`lines ls` previews queued lines without consuming or acknowledging them. Reading a preview does not cancel later idle delivery. A saved in-flight line is never blindly retyped solely because a runtime status update is missing; an ambiguous submission becomes a visible failure for inspection. Crash recovery and explicit `lines retry` (for a line needing attention, `--unclear`) can still redeliver, so task acceptance remains bound to the immutable packet.

Before idle delivery, and on each tick, task packet locators proven closed, reassigned or superseded by the current ledger leave the inbox and failed queue. An obsolete in-flight locator is retired without sending terminal keys. Pruning never clears input: the prompt API sees only a visible line, so even an exact visible match cannot prove the owner added no continuation text. Nonempty or unreadable input is preserved with a crew-scoped inspection notice; the notice resolves when input is visibly empty. Queued replacement work waits for a readable empty prompt, and never appends to the preserved draft. Ordinary messages and locators for missing/unreadable tasks are preserved.
