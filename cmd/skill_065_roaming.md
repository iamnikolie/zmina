## Roaming — one role over several nodes

A role placed on a list of nodes runs a copy on each of them (Placement). **`roam: true`** makes it one agent instead: it
runs on **one node of its place at a time**, the holder, and every other node of the list treats it as placed elsewhere.
The place is the owner's consent: the role may be held by any node it lists, and by no other.

```yaml
nodes: {alpha: {}, beta: {}}
roles:
  analyst: {place: [alpha, beta], roam: true}   # one analyst, on alpha or on beta
  ops: {place: [alpha, beta]}                   # a copy on each node, as before
```

- **Refused, never half taken.** `roam: true` is ignored, with a load warning that says why (`role X: roam: true is
  ignored: …`, in `zmina doctor`), for a crew with no `nodes:`, the dispatcher, a temporary role, a pool
  (`instances` over 1), a runtime other than claude, and a role whose place lists fewer than two nodes of the file. An
  ignored key leaves the place meaning what it always did: a copy on each node. A watch has no `roam` key.
- **A crew with no `roam: true`** reads nothing of this: its hello, its lines and `zmina ls` are what they were.

### The holder record

Each node keeps `roam/<role>.json` next to the crew file: `{"holder": "beta", "epoch": 2, "hop": "<hop id>"}`.

- Before any record the holder is **the first node of the place list**, epoch 0; reading writes nothing.
- The epoch rises by one with each hop, so of two records the higher epoch is the later. A node takes a record a peer
  of the crew tells when its epoch is above its own, and never a lower or an equal one, one from a node the file does
  not list, or one that names a node outside the role's place. A peer tells its records in its hello (every sync) and
  on each line or task it sends to a roaming role; the ticker takes the hello's at its next beat, a line's is taken as
  it arrives.
- The record is written under the crew lock, read again under it, and put in place atomically.
- **A record that does not read, or names a node the place does not list, runs the role on no node** (a load warning
  says so): which node holds it is not known, and a guess could start it on two. Remove the file to go back to the
  first node of the list, or let the next hop settle it.

### What follows from the holder

- **Only the holder starts the role**: its ticker, `zmina up`, `restart`, a wake and a task's start. Anywhere else the
  start is refused with the line Placement gives, naming the holder: `analyst is placed on beta (it roams over alpha,
  beta), not on this node (alpha): …`.
- **Lines and tasks go to the holder.** `zmina send analyst …` and `zmina task new analyst …` from a role on another node
  travel as to any role placed elsewhere (Placement: A line to a role placed elsewhere), to the node this node's record
  names, with that record on the body. The receiver takes a later record first; if it still does not hold the role, it
  refuses the line for good, naming the holder it knows (`analyst is held by alpha (it roams over alpha, beta), not by
  beta: a line for it is not carried on; write it again, and it goes to alpha`), and the writer is told as for any
  refused line. Its node hears the later record in the next hello, so the line written again goes there.
- **The role writes from any node of its place**: a line or a task in its name from such a node is taken, whichever node
  the receiver thinks holds it.
- A roaming role up on its holder and on another node is a role on two nodes (Placement: Drift and double running).

### Where it is now

- **`zmina ls`** marks it wherever it is: `analyst (roams: alpha, beta; held by beta)`, `held by no node` when the
  record does not read. `zmina ls --json` gives `"holder"` (`"-"` for none) beside `"place"`.
- **`zmina doctor`** and **`zmina node ls`** say, under placement, `analyst roams over alpha, beta: held by beta (epoch 2,
  hop <id>)`, and warn when a node of the crew told a later record (taken at the next beat) or another holder at the
  same epoch.
- **`zmina ls`** and the events (`hop-asked`, `hop-begun`, `hop-waits`, `hop-done`, `hop-aborted`, `hop-taken`) say where a hop is.

### A hop: the role goes to another node of its place

| Command | Does |
|---|---|
| `zmina seat hop <node>` | the role itself (`$ZMINA_ROLE`), on the node that holds it: asks to go to `<node>` and returns at once. |
| `zmina seat hop <role> <node>` | the same, by the owner's hand (a role names only itself). |
| `zmina seat hop <role> <node> --resume <id>` | take the open hop one step on now instead of at the next beat. |
| `zmina seat hop <role> <node> --abort <id> [--force]` | call it off: the role stays, on its tasks and its conversation. Refused once the other node took it; `--force` (the owner's hand) does it without that node's word, and may leave the role on both. |

- **Who.** The role itself, when it needs what only another node of its place has (a tool, a repository, a file), or
  the owner's hand. Nobody else: a role does not send another. `<node>` must be in the role's place, and the hop
  starts on the node that holds it. One hop of a role at a time; a move of it waits for the hop.
- **When.** The request is kept and the command returns: the ticker of the holder begins the hop at the role's next
  idle moment (its turn over, its input line empty, no queued line, no check running), so a role that asks for it goes
  at the end of that turn. A down role goes at the next beat.
- **What travels.** The role's tasks, as a move carries them (parked here, their branches and uncommitted work via
  `origin`, taken there under new ids with their origin), and the conversation it was on (`claude --resume`): packed
  from this node's namespace, sent node to node in signed chunks, placed in the target's own namespace for its own
  directory with its paths rewritten. The two nodes may keep different `dir:` and `namespace:` (in `nodes:`). The place
  does not change: only the holder, one epoch up. No `crew push`, no restart by hand. Uncommitted work in the role's
  own directory (not a task's worktree) is refused, named: commit it, then ask again.
- **What each node has.** `has:` under `nodes.<node>` says in a few words what that machine has that another may not
  (`beta: {has: "the owner's laptop: the local code, a browser with his logins"}`). A roaming role is told at every start
  (its boot) that it roams, over which nodes, what each has, which one it is on, and that `zmina seat hop <node>` takes
  it there: so it goes by itself when it needs what only another node has, and when the owner says so in his own words
  ("go to the laptop"), with no command of his.
- **Where it arrived.** The role resumed by a hop reads first one line: where it came from and where it is now, its
  directory here (a path of the other node in its conversation may not be here), what this node `has:`, what of its kit
  does not resolve here, the tasks it brought under their ids here (`T-7 (was alpha/T-3)`), and the way back.
- **A node with no address** (a laptop that reaches the server by ssh on its own sync rounds, which the server never
  dials): a hop to it waits once the role is put down and its work packed, `zmina ls` saying `hopping to beta: waits for
  beta to call in (for 0m)` beside the holder and `zmina doctor` the same; the event is `hop-waits`. The laptop's next sync
  round with this node (its ticker, about every minute; `zmina node sync` at once) carries the hop over its own stream
  (Mesh terminals: Call-back), and it completes there as any hop. A conversation too big for one call-in goes
  on at the next. `--abort` calls it off while it waits, and a hop that has not heard from the laptop for 30 minutes
  (off or asleep) is called off by itself, `beta did not call in for 31m`: the role goes on here on its tasks and its
  conversation. A take whose answer was lost waits the same way for the laptop's word (`waits for beta to call in and
  say whether it took the role`), never given up: only `--abort --force` ends it without that word. A node with no address whose zmina does not
  call in (`call_back`, Mesh terminals) is refused when the hop is asked. A move (`zmina seat move`) is the owner's
  node's: to the owner's own laptop it is a step of that node itself; to another node with no address it is refused at
  its first check, before anything is parked.
- **Safe on failure.** The target resumes the role on its conversation and keeps its receipt, the point of no return,
  before anything is closed here. Until then any failure (refused, not reachable, a process that died) puts everything
  back: the tasks open again here, the role resumed here on its conversation when it was up, the role and the
  dispatcher told why. A take whose answer was lost is asked again at the next beat; the target says whether it took
  the role.
