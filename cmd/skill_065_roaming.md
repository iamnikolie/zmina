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
- **A hop** (moving the holder, with the role's conversation and tasks) is not a command in this build: the holder
  stays the first node of the list, or what a peer's later record says.
