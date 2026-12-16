## Later — the parked list

Decisions and ideas the owner put aside to come back to, held by no role. One file per item in
`<crew dir>/later/L-<n>.json`, written alone under the state lock like tasks (a damaged file loses one
item; a new one is numbered above every file). A closed item stays on disk with its state —
`done`, `dropped`, or `taken` with the task it became — so the link survives. An item parked from a
task (`task park`, a released role) also keeps `from`, `role` and `session`: the task, its role
and that role's conversation.

An item zmina files into on its own has a `key` naming what it is for: the next filing appends its lines to the open item of that
key (a line it has is not added twice) and starts a new item when that one was done, dropped or taken. The minor findings of
accepted reviews (Review) are one such item for each repository: its text is `Minor review findings: <repo>` and a line for each
finding, `- T-14 api/login.go:40 [security] — <what it says, one line, cut at 1000 characters>` (the reviewed task, the
`path:line` the finding names, the class when the reviewer marked one; each part but the task and text is left out when the finding
has none). `later ls --full` shows it whole; `later take` makes one task of it.

| Command | Does |
|---|---|
| `zmina later add <text...> [--note …] [--until <when>]` | park it; prints `L-3`. With `--until` (see Alarms) it comes back to the owner's todo at that time, through the notify command too: `L-3 · back Mon 2 Nov 09:00 (in 19h) · R-5`. |
| `zmina later ls [--all] [--full] [--json]` | what is parked, oldest first: id, age, text (` · note`), one line of 100 characters (`--full`: whole); an item that comes back on a day (`--until`) starts `[back 11-12 09:00]`, in the crew's time zone. With items over 14 days a last line says how many, and how many have no day to come back. `--all`: closed too, with their state. |
| `zmina later done <id>` / `later drop <id>` | take it off the list (`--note` replaces its note); a task parked as it that is a step of an open work is dropped by the next work beat, and the dispatcher hears of the work (Works). Ids: `L-3`, `l-3` or `3`. An item an open sweep lists (below) is refused without a `--note`. |
| `zmina later keep <id> --note "<why it still stands>"` | stamp an open item as reviewed now (`reviewed` in its file and in `later ls --json`; a file from before reads as never reviewed) and replace its note. `--note` is required. In an open sweep it also records `kept_for: T-n`, the sweep it answers. |
| `zmina later sweep <role> [--older 14d] [--max 12] [--dry-run]` | hand `<role>` the stale items as one task (see Sweep). `--dry-run` lists the items and makes nothing. |
| `zmina later swept <task-id>` | the sweep task's own check: exit 0 when every item it covers is closed, taken or kept for it (`kept_for`); else exit 1 naming those without a verdict. |
| `zmina later take <id> <role> [--repo r --worktree --base b]` | turn the item into a task as `task new` would (asked = its text, note `from L-1: <its note>`) and close it as `taken T-n`. Carry its checkpoint, incomplete marker and conversation references into the new task; queue the current role-shaped handoff packet locator. If worktree creation fails, the item stays parked. The works a task parked as the item is a step of (the open ones) go on with the new task: it is a step of them; the work beat then drops the parked task (Works). With `reconcile: assign` a down role is started on the task (see Reconcile). An item parked from a sweep task is a sweep again: the new task lists the items that sweep still has no verdict on, with a text of its own and the same gate (none left: refused, close the item). |
| `zmina later take <id> <role> --resume` | also start the down role on the stored conversation the item was parked from, then queue a short handoff packet locator (it goes with the first beat after the role has booted; `later take` without `--resume` to a role that is up delivers it at once). Read the packet and current `task show`/Note, and run its exact `task accept` command before work. Only for an item parked from a role task, into the same base role (or a copy such as `dev#2`), while the role is down. Prints `… · L-1 taken · dev#2 up on <session>`. |

`zmina ls` ends with `later: N parked` while the list is not empty; nothing else reminds, but `--until`.
`zmina log --task L-3` shows an item's history; `doctor` names damaged files.

**Sweep.** Parked items go stale. `later sweep <role>` makes one task for the role, the way `task new` does (routes'
record, handoff packet; the pick is not held to `route_override: required`), over the open items that are at least
`--older` old and were not kept within it, are not waiting on a future `--until`, are not back on the owner's todo and are
not a released role's sweep put away: oldest first, at most `--max` (1-25). The task keeps their ids (`sweep:` in its file)
and its text lists each as data, not instructions: id, age, where it came from, and its text and note quoted, cleaned (control
characters gone, session tags masked) and cut (`later ls --full` shows it whole). Per item the role gives exactly one verdict,
after checking the code and the repo, not the text: resolved, `later done L-n --note "<evidence>"`; unwanted, `later drop
L-n --note "<why>"`; real work, `later take L-n <role>` (the dispatcher's own sweep) or a `zmina send dispatcher --when-idle --signal`
plus `later keep L-n --note "proposed to the dispatcher: …"` (any other role: handing out is the dispatcher's); the owner's
call, `zmina todo add …` then `later keep L-n --note "asked: A-n"`; otherwise `later keep L-n --note "<why>"`. No stale item:
it says so, makes nothing, exit 0. An open sweep refuses another. A task file that does not read is warned of on stderr by
hand and goes on; so is a parked file that does not read (no sweep covers it). `later ls` ends with `sweep T-14 open: 5 of 12 without a verdict`; `task show` has a `check:` line for it. A
sweep task is never taken for the work of a watch's note, whatever urls its rows hold.

Closing the sweep: a sweep has no worktree to run a check in, so `task done`/`task set <id> done` itself asks
`later swept` and is refused (`has parked items without a verdict`) while an item has none, or while a file of the parked
list does not read (it may be a stale item the sweep missed; mend or remove it); the owner and the dispatcher
`--force` it, recorded as `unchecked`. Dropping a sweep is not asked anything. `later_sweep: {role, every, older, max}`
in the crew file (role must be one of the roles, and not a `runtime: pass` one, which takes no task; every default 7d, older 14d, max 1-25, 0 or absent 12; off when absent)
has the ticker make one after the beat's locked steps, when none is open, the newest sweep task is over `every` old (the
ledger says; nothing is kept in `state.json`), at least 3 items qualify, the shift runs, no task file is unreadable and the
role holds no active task: event `later-sweep`, a line in the tick output. `later-sweep.json` beside the crew file keeps
when to look next (`not_before`: the last sweep plus `every`, or an hour on while too few items qualify, a sweep is open
or a task file does not read) so a beat that is too early reads nothing; a failed attempt (before any task exists) is
tried again an hour on, and each reason is one `later-sweep-failed` event a day. A role that is down is not started; the
usual unaccepted-task note follows.

Every zmina that works the crew's directory (ticker, courier, roles' sessions, the owner's shell) must be this build or
newer before `later_sweep` is set or a sweep is made: an older one only warns of the unknown key, and drops `sweep`,
`reviewed` and `kept_for` from a task or item file it rewrites, so the sweep loses its gate and its verdicts.


For a parked task with execution history, check `zmina execution resume T-1` on the source first. A changed input needs a reviewed checkpoint. The new task keeps the stream and needs revalidation under its new ID before forwarding effects.
