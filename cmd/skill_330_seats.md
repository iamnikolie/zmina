## Seats — editing the crew file

| Command | Does |
|---|---|
| `zmina seat add <role> [--about … --dir … --boot … --model … --keep … --args=--chrome,--x --resume always --schedule "…" --prompt "…" --expires 3d]` | add a role. `--expires` takes `12h`, `3d`, a date or a date and time. |
| `zmina seat set <role> key=value …` | change keys; `key=` removes one. Keys: runtime, profile, codex_transport, codex_home, reasoning_effort, service_tier (`default`/`priority`), sandbox, approval_policy, mode (Antigravity roles), session, dir, boot, builtin, keep, model, args (`[--a, --b]` or `--a,--b`), about, remote_control, read_guard (`true`/`false`), delivery (`native`/`tmux`), resume, handoff (a block, as in the crew file), schedule, prompt, pace (`on`/`off`), fresh_each_run (`true`/`false`), expires, context_max, context_action, drop_tools, keep_tools (lists, like args), release_idle_minutes, restart_at, restart_idle, restart_done, batch (`batch=5m`, The batch window), budget (dollars a day, a number: `budget=20`, written unquoted), instances (`instances=6`, Routes), lead (`lead=research-lead`, the role it works under; the file's checks refuse a lead that is no role, the role itself, the dispatcher or a role with a lead of its own). Not `rank` or `rules`: keys of the crew the owner writes by hand in the file, refused whoever runs it. Not `place`: where a role runs is one declaration for every node (Placement), so on a crew with `nodes:` `place=` is refused: use `zmina seat move`. A role's own session (or a copy's of it) is refused its own restart_at, restart_idle, restart_done, fresh_each_run, context_max and context_action: the owner or the dispatcher changes them. |
| `zmina seat remote <role> on\|off` | open a Claude role to Remote Control or close it: its `remote_control` key, and a running session opened at once with no restart; off withdraws an activation still waiting and otherwise leaves the flag out at its next start, a requested policy only (see The crew file). A copy (`dev#2`) and a Codex role are refused. |
| `zmina seat rm <role>` | remove a role that is down and holds no active task (`--force` despite tasks). |
| `zmina seat add <role> --temp --expires 3d --budget 5 [--about … --model … …]` | add a temporary role (owner's hand only): a role for a short purpose ("watch the dispatcher for 3 days") that never goes to git. Both `--expires` (30 days at most) and `--budget` (dollars a day) are required; `--instances` is refused. Made on the crew's home only: on a crew with `nodes:`, refused on another node and on a machine that is no node. See Temporary roles. |
| `zmina seat promote <role>` | make a temporary role permanent (owner's hand only): its entry is written into the crew file through the normal seat edit (checked, kept in the history, committed in the crew file's clone), every key but `expires`, then it leaves the store. Its session runs on. Run again after one cut short (the role in both), it drops the leftover entry. |
| `zmina seat merge <pair> --into <role>` | fold a hand-made pair (a second entry of a role for another node) into the role: the pair's place joins the role's (`place: [alpha, beta]`, each node once, on a crew with `nodes:`), the pair's name and its own old names join the role's `was:`, and the pair's entry goes, its other keys with it (said, and kept in `zmina crew history`). What the pair held is then the role's as Old names says: its tasks, queued lines, state, delivery, rotations and last conversation, so `up <role>` there resumes it. Made on the pair's node: refused elsewhere, for a pair placed on more than one node, while the pair or the role's copy there is up (`zmina down` it first), and for the dispatcher or a copy (`dev#2`). Then `zmina crew push` sends the file to the other nodes. |
| `zmina seat place add <role> <node> [--up]` | place a role on one more node of `nodes:`: that node runs a copy of it too once it holds the file (`place: beta` becomes `place: [beta, alpha]`). Refused for the dispatcher, a node not in `nodes:`, a node it is placed on already, and a crew without `nodes:`. In git the edit is committed and pushed, and the other node takes it by itself (The crew file). `--up`: the copy is started there once that node has the commit, told how to get the work from the copy that has it (`Zmina-Up` trailer); on this node it is started at once. This one command is the whole of putting a role on another machine: no `git push`, `git pull`, copy of a file or `zmina up` by hand. |
| `zmina seat place rm <role> <node> [--force]` | drop a node from a role's place (one node left is written as `place: <node>` again). The copy's tasks and session are on its node, so it is made there: refused while that copy is up, or holds active tasks unless `--force`; from another node refused unless `--force`. A role keeps one node at least (`zmina seat rm` removes it, `zmina seat move` moves it). |

Every edit keeps the file's comments, is checked by loading it before it is written (a crew that
would not load is never saved), keeps the previous file in the crew file's history, and is committed in the crew file's clone
(The crew file lives in git).

### Temporary roles

A temporary role (`zmina seat add <role> --temp`) works like any role: it takes tasks, its alarms ring, it shows in `zmina ls`
(marked `temp, until <date>`, `--json` `"temp": true`) and on the ui board, and its spend is counted. It is never in the crew
file: it lives in `crew.d/temp-roles.yaml` beside it (the crew file's schema, `roles:` only), on the node it was made on and no
other. It is never committed, never pushed by `zmina crew push`, never in `zmina crew history`, never told to peers in the
node's crew health, and the crew file's sum is the file's alone. Every load merges it in; what is wrong with an entry (a name
the crew file has too, no `expires` or `budget`, `place:`, `was:`, `instances:`, a `lead:` that is no role of the crew file, a
name of a watch, an old name or the owner) is a warning, said once, and the entry is left out: the crew file is never stopped
by it. The 30 days hold at load too, whoever wrote the file: an entry whose `expires` is more than 30 days after the store's
last write is left out. An entry left out for what it is runs as no role, and the beat still removes it, with its tombstone, at
its `expires` (at the latest 30 days after the store's last write). `zmina seat rm` refuses a role a temporary role names as its
`lead:`. A name the crew file has too is the file's (what a promote cut short leaves): the next beat drops the entry.
`zmina seat set`, `seat remote` and `seat rm` work on it as on any role and write the store alone; its `expires` (30 days at
most) and `budget` are the owner's hand's to change, and neither is removed. `zmina seat rm` keeps a tombstone
(`crew.d/temp-roles.gone.json`) so its spend is still counted. `seat merge`, `seat place` and `seat move` refuse it.

Past `expires` the ticker releases it as an idle role is released (asked to park its tasks; after 3 minutes, at its first quiet
moment, what it did not park is parked and it goes down), with nothing to call it off but a later `expires`; 15 minutes after
the release began it goes down whatever it is doing. Once down, what it still holds is parked, and it is removed from the
store, with its tombstone, its alarms taken off, a `temp-removed` event and a note to the dispatcher. Each step (the release,
the parking, the removal) first reads the store and the crew file again under the lock: an `expires` moved since, or a
promote, stops it. No start of any kind starts one past its `expires` (`zmina seat set <role> expires=3d`
gives it more time).

### The crew file's history

Every change of the crew file keeps the version it replaced in `crew.d/history/` beside it, one file per version
(`<UTC time>-<hash>.yaml`, with a `.json` of who and how), the newest 30, and past them, for each kind of `rules:`, the
version that wrote the value the file has now, whoever wrote it, with the one before it: a rule the owner's hand set on
stays his however many edits came since, and one another hand wrote never passes for his (Rules): a kept version that does not
read names no writer, so the kind reads as shadow until he sets it again. Each is also one `crew-changed` event in
`zmina log`: the role it is about when it is one, what changed (`dev: model, args`, `added scribe`, `crew: notify`)
and by which command (`zmina seat set`, `zmina crew retire`, `zmina crew history --restore 2`). An edit made outside
zmina (an editor, a role writing `crew.yaml` itself) is seen by the next command that loads the file, which keeps it
as a version `edited by hand` and logs it the same way; a command that finds the file as last recorded writes
nothing, so the ticker's every beat costs one small read.

| Command | Does |
|---|---|
| `zmina crew history [--json]` | the versions, newest first: number (0 is the file as it is now), when, who, what changed and how. |
| `zmina crew history --diff <n>` | what changed between version `n` and the file as it is now (unified diff). |
| `zmina crew history --restore <n>` | put version `n` back. It must load; what it replaces is kept as a version, so a restore can be undone. Works when the file now does not load. It replaces the file it read and no other, as a seat edit does: an edit, a push or a hand edit that landed between its read and its write is refused (`the crew file changed meanwhile, run it again`), nothing is written, and the newer file stays. A version that adds, changes or takes away `org:` is restored by the owner's hand only: a role is refused, naming the change (membership of an organization is the owner's); so is one that changes `rules:` (which decisions a rule takes in his place is his) or `rank:` (the order of his crews is his). |
| `zmina crew pull <node> [--diff] [--write]` | which roles and keys of this crew's file differ on another node of its `nodes:`; `--write` takes that node's file here (owner's node only; nothing is written there). See Placement. |
| `zmina crew push <node> [--create] [--base <sum>]` | send this crew's file to another node of its `nodes:`, in place of that node's (owner's node only; compare and swap on the file last sent or confirmed there, so an edit there is never overwritten unseen). The node keeps what it replaces as a version: by `mesh <owner node>`, how `crew push`. See Placement. A role asks the owner for one with `zmina todo add --action crew-push <node>` (Todo). |
| `zmina seat move <role>[@<node>] <node> [--wait 10m] [--resume <id> \| --abort <id>] [--force]` | move a role with its tasks to another node of the crew (owner's node, owner's hand): it parks and goes down, its branch goes by `origin`, it is placed and started there, and the two crew files are one file again. A role placed on several nodes moves one copy, `<role>@<node>`: the list keeps its order with the node it left replaced (`[alpha, gamma]` to `[beta, gamma]`); a bare name, a node with no copy, and a node that has one already are refused. See Move. |

