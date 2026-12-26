## Placement — one crew on more nodes

A crew that runs on more than one machine is **declared once**. The crew file names the nodes and where each role runs;
the file is the same, byte for byte, on every node, and each node runs only its own slice with its own ticker, state
and ledger. A file with no `nodes:` is the one-machine crew it always was: nothing below applies to it, and its
hello, branches and ticker are unchanged.

```yaml
name: acme
home: alpha                  # required once nodes: is set: runs the roles with no place, and a dispatcher
nodes:                       # the member nodes; each value is what that node sets for itself
  alpha: {}
  beta:  {claude: /opt/bin/claude, notify: [push, --x]}
roles:
  dispatcher: {}
  dev: {place: beta}         # a node's name; default: home
  analyst: {place: [alpha, beta]}  # a list: each node runs its own copy
  ops: {}                    # home
```

- **`place`** is a node of `nodes:`, or a list of them. A list (`place: [alpha, beta]`) runs **one copy of the role on
  each node it names**: the same entry (boot, kit, model), each copy with its own conversation, tasks, ledger and state on
  its node; `place: beta` is a list of one and reads as it always did. With `roam: true` the list is one agent held
  by one of its nodes at a time instead (Roaming); with `twin: true` the copies stay, one on each node, and behave as one agent,
  each told what the others did (Twins). Where a line names the role's place it says the
  list (`alpha, beta`). A line or a task for the role goes, as before, to the copy on this node when the list names it,
  else to the first node of the list; **`<role>@<node>`** names one node's copy (below, A line to a role placed elsewhere);
  `zmina seat move <role>@<node> <to>` moves the copy on one node (a bare name is refused for a list), and
  `zmina seat place add|rm <role> <node>` adds a node or drops one. A `place` (or an
  item of the list) that is no node of the file is a load warning; a role none of whose places is a node runs on no node,
  and `zmina doctor` and `zmina node ls` say `held by no node`. A node named twice in the list is warned of and runs one copy; an empty list (`place: []`) runs on home as no
  `place` does, and is warned of (`role dev: place: [] lists no node, so it runs on home (alpha) …`). `home` that is no node of the file, or missing once
  `nodes:` is set, is a load error. `home:` or `place:` with no `nodes:` (or with `nodes: {}`) mean nothing and are warned of.
- **The dispatcher is replicated**: it runs on `home` and on every node that holds at least one role of the crew. A
  node's dispatcher coordinates that node's slice. Work for a role on another node is written to that role by name (`zmina
  send <role>`, `zmina task new <role>`), and zmina carries it there; nothing goes through a dispatcher to be passed on.
  `zmina send <node>/<crew>` (a default crew: `<node>`) is a line for that node's dispatcher itself. A `place:` on the dispatcher
  is ignored, with a warning.
- **A temporary role** (`zmina seat add --temp`, Seats) is never placed: it is in no file a node is sent, runs only on the node
  it was made on (the crew's home), counts for no node's dispatcher and is no role a peer hears of; `seat place`, `seat merge`
  and `seat move` refuse it. A machine that is no node of the file merges none.
- **Per-node keys** sit under `nodes.<node>` and are merged over the top-level keys when that node loads the file:
  `prefix, claude, codex, antigravity, namespace, dir, agents, notify, notify_on, quiet_hours, plugins, drop_env, timezone, courier,
  worktree_gc, lessons, spare, retired, moved_to, go_cache, cleanup, has`. A key a node names replaces the crew's whole (a `notify` string over
  a list, a list over a string; `""` or `[]` says none), one it does not name stays; a key with nothing under it (`notify:`) is null and
  changes nothing. There are no per-node role keys: paths are the same on every node, and session names follow `prefix`.
  Anything else under a node (`roles`, `place`, `home`, a typo) is not per node: under **this node's** entry it is a **load
  error** naming the key and its line, so this node does not start on a file it would half read; under another node's entry
  it is a warning that the entry is ignored here, so one node's typo, or a key a newer zmina added, stops only the node it is for.
- **Which node this is** comes from `~/.zmina/mesh/node.json` (`zmina node init`), read only for a file that declares
  `nodes:`, and matched against `nodes:` exactly (`Alpha` is not `alpha`). It **fails closed**: a machine whose name cannot be
  read (no file, one that does not read, a name that is no node's) and a node the file does not list run **nothing** of the
  crew: no role, no dispatcher, no job of the beat (below), no detector. The beat only shows that the ticker runs and says,
  once a day in the log (`node-not-running`), why; every command warns on every load (`zmina node init`, or list the node),
  and `zmina doctor` fails for an unreadable name and warns for an unlisted node. Guessing instead would start every role a second time.
- **No secrets in the crew file**: it is copied to every node, and `claude`, `notify` and `plugins` run as commands there.
- **A per-node `prefix` renames every session of the node** (`zm-dev` becomes `be-dev`): a crew that is running on it keeps the old
  sessions as sessions no role names, and starts its roles again under the new names. Stop the crew on that node first
  (`zmina down --shift`: every role goes down), then change the prefix, then `zmina up --shift`. Set it before a node first runs the crew, or not at all.

### What runs on every node that lists the crew

The beat's jobs for the crew itself are not placed: each runs on **every listed node, on that node's own ledger, state and
files**, and none on a node that runs nothing of it. They are: the morning line for the dispatcher (`morning:`, that node's cost), pushes through
`notify` (`notify_on`), plugins, lessons (`lessons:`), the count of the shifts (`learn:`, every crew of that node into that node's history), the review loop (`auto_review:`), the merge loop (`loop:`), the later sweep (`later_sweep:`), the daily
worktree sweep (`worktree_gc:`), the budget notes, and the dispatcher's own `schedule:`. A job that
would be done twice, with two lessons runs or two pushes of one reminder to one bot, is kept to one node by the keys a node may
set for itself: `lessons: off`, `plugins: []`, `notify: []` (or `notify: off`), `worktree_gc: off` under the nodes that should not. The
rest have no per-node key and are kept to a node by the role they act through: a `later_sweep:` or `schedule:` for a role
placed on one node is made there and refused on the others (the task for a role placed elsewhere is refused, and the sweep says so
once a day), and `auto_review:` reviews with the seats of its own node. The courier and mesh sync are the node's, not the crew's.

**A detector (`watch:`) is the exception: it runs on one node only**, `home` unless it says `place: <node>`. It is a listener,
and on two nodes it would note every event twice, to two dispatchers, who would give one merge request to two seats. The
other nodes never run it, by the beat or by hand (`zmina watch run`, `--dry-run` too, `baseline` and `forget` there name
the node), and `zmina watch ls` shows it as `placed: <node>` (`--json`: `place`, `away`). The node must run a dispatcher
(home, or a node that holds a role), since a watch's notes go to its node's dispatcher: a `place` that is no node of the
file, or a node with no role of the crew, is a load warning and the watch runs on **no** node (a `zmina seat move` that takes
the last role off a watch's node leaves it so: move the watch's `place` with it). `place:` with no `nodes:` means nothing
and is warned of. The node that runs a watch needs what its source needs (the `gl` profile, the script and its credentials).

- **Every node on a zmina that knows `place`, and the file pushed, before a crew over nodes has a watch.** An older
  zmina ignores the key and runs every watch; a node that holds the file from before a `place` changed runs by the old one.
- **A watch that changes node starts there with nothing**: with `baseline: true` (the default) its first run records
  what is true and notes nothing, with `baseline: false` everything its source reports is news once more — set
  `baseline: true` for the first run after a change of node. What happened between the old node's last run and that
  first run is recorded, not noted.
- **The node it left** drops what it kept of the watch, except the keys whose notes still wait on an ack: its dispatcher
  heard of them, so they stay in that node's state until acked (`zmina watch ack` works there), and the rest goes with
  the last of them. They show in `zmina watch ls`, in the dispatcher's pending brief and in its recovery pack
  (`watch_keys`), and nowhere else: nothing says them again, because a key's renotify is said only inside a run of its
  watch, and the watch no longer runs on this node. A key whose note a task carries is acked already: the node records
  that at its next command, so the state goes once nothing else waits. A watch that comes back before that finds
  those keys as it left them.
- **A key still waiting on the node a watch left is noted again on the new node with `baseline: false`.** The new node
  starts with nothing and does not know the old node's waiting keys: with `baseline: true` (the default) its first run
  records them and says nothing, so they wait on the old node's dispatcher alone; with `baseline: false` it notes
  every key its source reports, those too, and one key can then wait on two dispatchers, who may give one merge
  request to two seats. Ack such keys on the old node first (`zmina watch ack`), or use `baseline: true` for the first
  run after a change of node.

### What a node does with a role placed elsewhere

- It never starts it, by any road: `zmina up` (one line, naming the node and how it is reached: `dev is placed on beta, not
  on this node (alpha): write to it by name from a role here (zmina send dev "<text>", zmina task new dev "<asked>"), and zmina
  carries it there; the owner reaches it with zmina attach beta/acme dev`), a `keep: always` restart, a
  schedule, an alarm's wake, the review loop, `zmina later take`, and with `reconcile:` neither `assign` nor `restart` (Reconcile).
  `zmina up --all` skips such roles. `zmina restart` and `zmina down --until` of one that is up here are **refused before anything is put
  down**: the start that ends them would be refused, and the role left down. `zmina down` of it works, and is the way out of a double run.
- Nothing is relayed: write to the role; zmina carries it to its node. `zmina task new <role>` (and `task new --route` whose
  routes pick such a seat) from a role placed here asks that node's ledger for the task (below): a task is on its node's ledger,
  and one node never writes another's. `zmina send <role> <text>`, a queued line (`--when-idle`) and `zmina tell <role>` from a
  role placed here go to it there (below, A line to a role placed elsewhere). From the owner's hand (no `$ZMINA_ROLE`) or as a
  role placed elsewhere they are refused with the same line, nothing queued: the owner reaches the role with `zmina attach
  <node>/<crew> <role>` there. The owner's answer to a question whose asker is placed on another node is recorded where the ask
  lives and is not carried: the answer says so, `dev is placed on beta/acme: not told from this node (zmina attach beta/acme dev)`.
- The ticker's beat skips it: no start, schedule, restart, release, trim or delivery (lines that wait for it keep waiting: the
  role is still in the file). The one thing it asks tmux is whether it is up here, and its `Up` in the state follows that, both
  ways, because it is what the hello tells as held. A session of it that is up here is **not an orphan**.
- If one is up here anyway (a hand start, a file copied late) the dispatcher is told once a day, `dev is up on this node
  (alpha), but the crew file places it on beta`, and nothing is taken down: two copies of one role is the owner's to
  settle (`zmina down dev` here, or change `place` on every node).
- If one still holds an active task or queued lines on this node (it was placed elsewhere after work was given to it) the
  dispatcher is told once: nothing here works on them. Park what it holds (`zmina task park <id>`) and give the work to
  it on the node it is placed on (`zmina task new <role> "<what remains>"` from a role here: zmina carries it there): a role moved with `zmina seat move` takes its work along, but
  that runs while the file still places the role where its work is. The note is made again only after the role held nothing.
- **Its `dir` is not checked here.** A role's directory may exist only on the node that runs it, so `zmina doctor` and `zmina ls` do not say
  `dir … is not a directory` (`bad dir`) of a role placed on another node, and the check of a seat edit leaves it alone; a role placed
  on this node is held to its directory as ever, and so is every role of a crew that declares no `nodes:`, and of a machine that is no node of the file.
- `zmina ls` shows it as `dev (placed: beta)` (`--json`: `place`, set for every role but the dispatcher of a crew that declares nodes, and `away: true` when the role is
  not this node's). `zmina route` answers `tell <node>/<crew>` for a rule that names
  such a seat (and `task new --route` then asks that node for the task, below), and the pool never picks one (it says `placed on beta/acme, not on this node` among the alternatives). A first
  review whose seat is placed elsewhere falls through to the seats of this node that the review rule lists next; only when none
  can take it is the answer a tell, and the review loop then notes it once for the dispatcher (`review seat reviewer is placed on beta/acme: tell
  beta/acme …`) and tells nobody for it.
- **Task branches** carry the node when the file declares `nodes:`: `zmina/<node>-<crew>-t-14` (`zmina/<node>-t-14` for the
  default crew), so two nodes pushing to one remote never pick one branch. Dots a git branch name cannot hold (two in a row,
  one at the end, a `.lock` end) are left out of the node's name there.
- **`zmina crew retire`** writes `retired` and `moved_to` inside `nodes.<this node>`, not at the top: the mark is this node's and
  does not travel with the file (so that node's file now differs, and `node ls` says so). `spare: true`, which only the file sets, is a per-node key too: put it under `nodes.<node>`. `zmina seat set <role> place=…` is refused on such a crew: `zmina seat move` changes it on both
  nodes. Any other `seat add`, `set` or `rm` on such a crew works, and says that it changed the file
  here only: the node then shows `differs from …` until `zmina crew push` sends the file.


### A line to a role placed elsewhere

`zmina send analyst <text>` as dev (`$ZMINA_ROLE`), where the crew file places dev on this node and analyst on another
node of its `nodes:`, writes a signed typed line from dev to analyst, keeps a record of it, queues it for that node and
hands it over at once when that node answers (else the ticker's next sync, every minute). It prints `queued <request
id>: a line for analyst on beta`, then where it is (`handed over to beta: queued for its role 10:04:12`, `it waits here:
<reason>`, or that it goes with the next sync), and `receipts: zmina lines receipts show <request id>`. With or without
`--when-idle` it is queued: whether the role is idle there is not known here. `--task T-n` (a task of this node) goes as
text, `alpha T-14`: there is no card of it there. The line waits there like a local queued line, as `from dev@alpha:
<text>` (`from dev@alpha (about alpha T-14): …` with a task), with an ack id: zmina's line, the role's to act on, and
**never the owner's approval**, whoever typed it on that node. To answer, the role there runs `zmina send dev <text>`: dev
is placed on alpha, so the same way takes it back. The crew file has to be the one registered on this node under the
crew's name (`~/.zmina/<name>/crew.yaml`, or the default crew): the answer and the receipts come back to that crew, so a
file kept elsewhere is refused before anything is queued.

The node that takes it checks, and refuses for good when it fails, with the reason: the line comes from the crew of the
same name; that crew declares `nodes:` and lists the writer's node; the writing role is one of the crew's and placed on
the writer's node; the role it is for is one of the crew's, not the dispatcher, and placed on this node (it is never
carried on to another); that role acks its lines (a role whose lines are typed into its prompt, `delivery: tmux` or a
runtime with no channel of its own, gives no ack and is refused). A role whose move is open there, or that is up from an
earlier zmina that gives its lines no ack id, keeps it waiting at the writer until the move ends or it is restarted; an
asleep role's line waits in its queue. A refusal goes back as a signed receipt, and the writing role gets a line `your
line <id> to analyst on beta was refused there: <reason>`, once: when its queue is full, a later pass of the ticker tells
it. Files of the crew need not be in sync for it, only these checks.

Receipts are the line's delivery track, each sent back once: `queued` (it waits for its role), `submitted` (it went
into the role's conversation), `read` (the role's own `zmina ack`; the owner's ack on its behalf is no read). `zmina
lines receipts` lists each as `<request id> · line · <stage> <time> · dev@alpha/acme → analyst@beta/acme · sent … · head`;
`lines receipts show <request id or envelope id> [--json]` gives every stage with the far node's time and when its receipt
came here, the refusal, and while it waits here, why. Records are kept 30 days; a copy of a line handed again is not
queued twice. Both nodes need this build: an older one does not say `crew_lines`, so the line waits at the writer with
that reason (`lines receipts show`), never sent as a plain line.

**`<role>@<node>`: one node's copy.** A role whose `place` lists several nodes has a copy on each; the bare name is the
copy on this node when the list names it, else the first node of the list. `zmina send analyst@beta <text>`, `zmina task
new analyst@beta <asked...>` and `zmina attach analyst@beta` name beta's copy whatever this node is: the line and the task
go to beta as above (same checks there, same output, same refusals: from a role placed here, as itself), and attach runs
`zmina attach beta/<crew> analyst` (the crew under the name this node registers it by). `analyst@alpha` on alpha is the
bare name, this node's copy. Refused here, nothing queued: a crew file that declares no `nodes:`, a node it does not list
(`analyst@gamma: gamma is not one of nodes: (alpha, beta)`), a node the role's place does not list (`dev@beta: dev is
placed on alpha, not on beta`), the dispatcher (`zmina send <node>/<crew> <text>` writes it), and `--node`/`--crew-key` beside it
on attach. A copy of a role with `instances:` is `dev#2@beta`. Lines a copy writes back come `from dev@alpha`: the same
address answers it. It is a form of the cross-node line, task request and attach: nothing new travels between nodes.

### Drift and double running

A node tells its peers, in its signed hello, for each crew that declares `nodes:`: the hash of its crew file (`sum`) and
the roles it has up (`held`, the dispatcher and copies apart). A crew that declares none tells neither, so the hello of
every other crew is what it was. Peers of an older zmina drop both fields; they send none. `zmina node ls` (a line per
crew under the node) and `zmina doctor` (`placement`) read them, for the nodes the file lists only (a peer's crew of the same name that is none of
them is another crew):

| Line | Means |
|---|---|
| `in sync with beta` | beta holds the same file, byte for byte. |
| `differs from beta` | the files differ (an edit on one node, a `crew retire`, a file not copied yet): `zmina crew pull beta` says which roles and keys differ; then one file to every node (`crew pull beta --write` takes that node's here, `crew push beta` sends this one there). |
| `beta tells no sum for this crew` | an older zmina that reads no `nodes:` (it runs **every** role: do not leave it so), or a file that declares none. |
| `dev is up on this node and on beta` | one role on two nodes: `zmina down dev` on the one the file does not place it on. Nothing is taken down by zmina. The ticker of each node also logs it, event `role-twice`, and tells its dispatcher once a day for each such role and set of nodes, while the other node's word is under 10 min old. Only nodes the file lists are believed (a peer that is none says what it likes), and a node that tells no roles cannot be seen at all. |
| `dev is up on this node, but the crew file places it on beta` | the same, seen from the state here. |
| `qa is held by no node` | its `place` is no node of `nodes:`. |
| (no line) | one seat per role: the ticker does not start again a seat that is down here while another listed node lately told it up (unless the file places a copy on both); it waits with no try counted. A start by hand or by a move is not held back: the row above tells of a double run. |
| `no word from gamma` | a node the file lists that this node has never met; or `no word from gamma about this crew`: met, and it tells nothing of a crew of this name (not pushed there yet). |

What a peer told may be a minute old (the ticker syncs every minute), and a peer that does not answer keeps its last word.

### Pushing the file: `zmina crew push`

| Command | Does |
|---|---|
| `zmina crew pull <node> [--diff] [--write]` | on the owner's node, by the owner's hand (refused as for `crew push`): read this crew's file as `<node>` holds it and say how it differs from this node's, role by role (`roles only on beta: poller`, `role dev differs in keep, place`, `keys that differ: morning`; comments, order and spacing are no difference); `--diff` prints the whole difference too. Nothing is written there: the request is a push based on no file, which the node refuses with the file it holds (signed, as any answer). `--write` puts that file in place of this node's (it must load here; kept in the history as `crew pull <node>`, compare and swap on the file read) and records it as the file that node holds, so the next `crew push` to it is based on it. |
| `zmina crew push <node> [--create] [--base <sum>]` | refused for a crew whose file is in git (The crew file lives in git): the commit goes by git. Otherwise on the owner's node, by the owner's hand (a command with `$ZMINA_ROLE` is refused, and a Codex session unless no crew of the node has a seat on the shared daemon and every one reads, see Organization; a role asks for one with `zmina todo add --action crew-push <node>`, and the owner's yes through a plugin runs it, bound to the diff he saw: Todo, A crew push asked of the owner): send this crew's file to `<node>` (a node of `nodes:`, not this one), in place of its own. The file goes as it is on disk, with the crew's key (`~/.zmina/<key>/`; `default` for the default crew). Refused, nothing sent, when that node did not say `crew_sync` in its last session. |

- **It replaces one file: the one this node last sent to that node, or last confirmed there.** The owner's node keeps, for each node and
  crew, the hash of the file it last pushed (written, or found in place) or left on both nodes with a move that ended `crew files equal`,
  in `~/.zmina/mesh/pushed.json` (never in `state.json`); the request carries it as its base. The node compares it with its file under
  the lock of its history and writes only on a match, so an edit made there since (a `seat` edit, a role editing `crew.yaml`) is never
  overwritten unseen, however lately the node told it in a hello: what a node tells is not what a push is based on. Another file: nothing
  is written, and the push prints which file the node holds against this node's, the difference (`-` there, `+` here) and the way on,
  `zmina crew push beta --base <its hash>`, for once you have looked. **A node this one has no record of** (never pushed to, or the
  record is gone) is based on no file, so one that has a file is refused the same way: the first push to a node is always looked at, and
  `--base` is how it goes on (there is no `--first`). Already this file: `beta already holds this file`, nothing written, recorded.
- **A crew that is not there** is refused unless `--create`, which makes `~/.zmina/<key>/crew.yaml` on that node, under a name of
  lower-case words joined by dashes that is none of the names zmina keeps in a crew's directory or under `~/.zmina` (every path of
  the crew's layout, `tasks`, `later`, `moves`, `lock`, `watch`, the stores beside it, `mesh`, `agents`, …) and in a directory that is not there
  yet. A push that fails after the directory was made takes away all it made. The line it prints says that **no ticker is installed there**
  and how (`zmina --config <key> ticker install`, on that node): a crew with no ticker runs nothing there. `--create` and `--base` are not both.
- **The file must load for every node it lists** (`nodes:`; each reads it for itself, so its overlay is merged and a key that is not per
  node, a time zone, quiet hours or a prefix that is of no use is an error) and declare `nodes:`, or it is refused and the old file stays: the
  owner's node checks it before it sends, and the node checks it again before it replaces. It is kept in the node's crew file history
  (`zmina crew history` there: by `mesh <owner node>`, how `crew push`) with an event `crew-changed`, and a ticker that reads it next
  beat acts on the new placement as above; nothing is restarted.
- **Nothing is written through a link out of the home**: the node resolves the crew's directory, its file and its history, and refuses
  a push to one that is, or lies below, a link that leaves `~/.zmina` (a crew file kept in a dotfiles repository is such a link; one that stays
  inside the home is a file like another).
- **A local edit and a push exclude each other.** `zmina seat` and `zmina crew retire` read the file, change it and save it through the same
  compare and swap under the history's lock a push takes, so a save of an edit that read the file before a push replaced it fails with
  `the crew file changed meanwhile, run it again` instead of winning. While a move is open on a node (its journal, or the owner's record
  of it) a push to it and a seat edit there are refused, naming the move and the way out (Move). For a crew with no `nodes:` nothing else changes.
- **This is remote command execution by design:** the crew file names `claude`, `notify`, `plugins` and the roles' boot lines, which that
  node then runs. It is the owner's authority, like `node enroll --cmd`. So the node takes a push (and a step of a move, Move) only as a
  request signed by the owner key and bound to that node's key and the session's challenge (the form `terminal_v2` brought: an old-form request is refused
  even with `strict_requests` off, and one signed for another node or session is refused), and also to **the node that sends it and the time**:
  the request carries the key of the owner's node and a `not_after` two minutes ahead, and the target refuses it unless that key is the one
  its session proved in the hello and the time is not past (a minute of clock skew is taken; one more than ten minutes ahead is refused).
  A challenge is signed by no one, so a certified relay could show the owner another session's and keep what the owner signs over it; it
  cannot send it on its own session (the key is the relay's), nor later. A tunnel through a relay carries the owner's own hello with the
  target, so a push and a move work through one. The node **signs its answer** (the session's challenge, the op, the status and a hash of
  what it carries) and the owner's node refuses one that does not verify, so a relay cannot make up a `put` or a conflict; whatever a node
  says that is printed (the difference, warnings, names, sums, an error) loses its control characters first. The file is at most 256 KiB;
  the crew's name is a plain name that is looked up among the node's own crews, never a path. A frame is read at most 4 MiB before the
  peer proved its key, 16 MiB after (a chat file is the largest): a longer line ends the session. A node of an older zmina does not know `crew/put` (or `role/move` and `role/take`,
  Move) and refuses it as an unknown op; the owner's node does not send it one: `crew_sync` is a word in the hello, signed over the other
  side's nonce like `terminal_v2`, one word for all three ops, and `zmina node ls` shows `crew_sync` or `no crew_sync` for each peer.
  `org/put` (an organization's declaration, `zmina org push`) is bound and answered the same way under a word of its own, `org_v1`, whose
  signature also covers the list of `(org, rev)` the node holds, so no one else can tell a rev for it. The shared space travels
  under `org_space` (Shared space): not the owner's but the calling node's requests, each signed with its key for the session. Crew
  files must hold no secrets: a relay sees what it carries.

### Tasks asked from another node

A task another node of a placed crew asked for keeps `remote_request: {id, from: {node, crew, role}, payload_sha256}`: the
request's id (stable across the sender's retries), who asked (node and crew from the signed envelope, role from the body) and
the SHA-256 of what was asked. `zmina task show` prints it as `asked from: alpha/acme/dev (request <id>)`. It is apart from
`origin` (a move's `<node>/T-<n>`), and a task may have both. The field is optional and only this build reads it: an older
zmina that rewrites the task drops it, so every node of a placed crew runs this build before any task crosses, and no older
writer touches that ledger after. `zmina seat move` refuses a role holding such a task, named, `--force` or not, until a later
build carries the request with the task. Each such request has a record of its own in `remote-requests/` (one file a request,
named by a hash of the sender's node, crew and the id, never by the id), written whole before anything is done for it: the payload
byte for byte, its sum, the task id reserved for it and the step reached (`received`, `reserved`, `created`, `worktree`,
`answered`, or `rejected` with the reason). The same id from the same node with the same payload is the same record (the work
goes on where it stopped, or the same answer is given again); with another payload or other roles it is refused and the record
is left. The task is written under the reserved id with a create that never replaces a file, so a step cut short makes it
again or finds it made; an id taken by another task in between is reserved anew. An answered record is kept 31 days after its
last change (past the 30 days a sender retries and a receiver remembers an envelope), and longer while its task is in the ledger,
whatever its state (a closed task may be reopened and closed again; below); one not answered until it is; a record
of another version, a damaged one, or one whose name is not its request's is not read and not written over.

`zmina task new analyst <asked...>` as dev on alpha, with analyst placed on beta, asks beta for the task: a signed request from
dev, as the line above goes, checked and refused before anything is queued as a line is (from a role placed here, as itself; the
owner's hand is refused; the crew file registered here). It carries `--title`, `--project`, `--repo`, `--worktree`,
`--criteria`, `--note` and `--wait` (ask and wait: the request says it waits, and the closure's outcome carries the task's answer, see Ask and wait under Tasks) only: any other flag (`--check`, `--url`, `--budget`, `--loop`, `--base`, `--json` …) is
refused, `drop --url here, or set them where the task is made, on beta`. `zmina task new --route` whose routes pick a seat placed
on another node (`zmina route` answers `tell` for it) asks that node for the task the same way, the routes' own flags (`--route`,
`--kind`, `--after`) spent on the pick; a review's (`--of`, `--branch`, `--rereview`) is filed on the node that holds what it reviews.
`<crew>/<role>` and `<node>/<crew>/<role>` naming this crew are the role, or its copy on that node (`send` reads them the same way). `--repo` names a repository of the crew there by its directory under that crew's
dir (`api`, `group/api`), never a path: an absolute one, `~` or `..` is refused here and there. It prints `queued <request id>: a
task for analyst on beta`, hands it over when beta is reachable (else the ticker's sync takes it), and `receipts: zmina lines receipts
show <request id>`; nothing is made on alpha's ledger. beta checks it as a line (same crew, alpha listed, dev placed on alpha,
analyst one of the crew's, not the dispatcher, placed on beta; a refusal goes back at once with its reason) and the fields again
(a worktree needs a repo, the repo a name), and only keeps the request (its record above); a role whose move is open keeps it
waiting at the writer. beta's ticker, each beat (`zmina sys tick`, after the sync), makes the task from the record: the id is
reserved, the task written with `remote_request` and `by: dev@alpha`, the worktree made on beta's own branch
(`zmina/beta-<crew>-t-<n>`, from the repo's current branch) when asked; a repo that is no directory of the crew under its dir (a
link or a parent checkout out of it too) is refused with the reason and no task is made. A record left `reserved` whose task is
written already (a beat cut short) resumes that task, whatever the crew file or the repo say by then: it is never refused once
its task exists, and a task file there that does not read keeps it waiting. A task whose worktree path is there already takes it
only when git lists it as the finished worktree on the task's branch (not locked, as git keeps one it is still making); an empty
directory git does not list is removed and the worktree made; anything else there keeps the request at `created`, the task open
and what is there untouched, said each beat. Then the receipt goes back: `created` with the task id, or `rejected` with why (dev
is told once: `your task request <id> for analyst on beta was refused there, no task was made: <reason>`). The task is handed to
analyst from the ledger: each beat hands every active task an answered request made that was never handed when analyst is up,
so a beat cut short after the receipt, or a probe that failed, is made good by the next. A `delivery` alone is no hand-out: it is
written before its line is queued, and one never submitted or accepted whose line is neither in analyst's queue, nor among its
failed lines, on its way (typed, posted), nor on a card that says it was taken or closed (a crash between the two, a full queue,
a state that did not save) is handed again, with one line; one that is down is
not started for it, whatever `reconcile: assign` says: a request from another node never acts as the owner's hand, the ticker or
the dispatcher there. A request that fails a step is said in the ticker's log and waits; the others the beat took up are saved. On alpha, `zmina
lines receipts` lists it as `<request id> · task · created beta T-1 <time> · dev@alpha/acme → analyst@beta/acme · sent … · <title or
asked>`, and `lines receipts show` adds `created by destination: beta T-1 at …`. A task request has no delivery stages; its task's
progress is beta's (`zmina --crew` there, or `task show beta/<crew> T-1`).

What became of the task goes back to dev, on two tracks with revisions of their own: its result (`result-ready`, a revision
each time the task's result changes) and its closure (`done`, `parked`, `dropped`; reopened and closed again is the closure's
next revision; a reopen alone says nothing). beta's ticker, each beat, writes the next revision in the request's record (its
event, what it reports, its gist) before it queues it, under an envelope id fixed by the request, the track and the revision, so a
beat cut short queues the same one again, as it was written. The gist is one plain line of at most 500 bytes: the note the task
was closed with, else its result's summary, else its title. alpha checks it against the request it sent (the crew and node it
went to, from analyst to dev, the task made for it; else it is refused with why, and nothing changes) and keeps the newest
revision of each track by its number, never by when it came: one not newer than the one kept (a replay, or one overtaken on the
way) changes nothing. dev is told each newest revision once, in the same save as the line: `beta T-1 result ready: <gist>`,
`beta T-1 done: <gist>` (`parked`, `dropped`), from `analyst@beta`, with an ack id; never the owner's approval. It closes and
changes nothing on alpha's ledger. A dev gone from the crew, or placed on another node by then, is not told: the record keeps
why. `lines receipts` then says `done beta T-1 <time>` (the closure, else the result; `(undelivered here)` when dev was not told),
and `lines receipts show` adds `done reported by destination: beta T-1, revision 2, at … (here …): <gist>` for each track and
`undelivered here: dev was not told: dev is placed on beta now`. On alpha a task request whose task was made is kept a year
past its last word from beta, closed or not (one with no task made, 30 days past its sending); then `lines receipts` no longer lists
it, and a short record of it is kept for good: the nodes and roles, the task made or the rejection, the newest revision of each
track, no gists. An outcome is checked against that record as against the full one, and a newer revision brings the request back
to `lines receipts` and is told to dev (or kept as undelivered). An outcome is never its own proof: one for a request alpha holds no
record of (never sent from there, or pruned by an older zmina) is dropped and logged (`task-outcome-unknown`). On beta the
request's record is kept while its task is in the ledger.

### Setting it up

**Every zmina must be this build before `nodes:` is set**, and before a `place:` names a list: an older build refuses a
file whose `place:` is a list. An older zmina reads `nodes:`, `home:` and `place:` as unknown
keys (warnings), ignores them and runs every role: that is the double running above. Update every node (`zmina version`;
`zmina node ls` shows `crew_sync` on each that is), write the file on the owner's node and send it to each other node with
`zmina crew push <node> --create` (or copy the same `crew.yaml` by hand: `zmina node ls` then says `in sync`), install
the ticker on each (`zmina ticker install`), and start the node you want first. Roles then run only where they are placed;
a node with no role placed on it and not `home` runs nothing.

