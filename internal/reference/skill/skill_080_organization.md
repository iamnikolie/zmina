## Organization — crews whose roles write each other

An **organization** is a thin layer over crews: their roles may write each other's roles, the crews stay apart (no
merged ledger, no shared seats, no routing across crews). It exists only by the **owner's signed declaration** and
only for a crew whose **own file says `org: <name>`**: both, or nothing opens. Outside an organization nothing changes.

**The declaration** is `~/.zmina/orgs/<org>/org.json` on each node, signed with the owner key (`owner.key`, the one
that signs node certificates):

```json
{"v": 1, "name": "acme", "rev": 2, "home": "alpha",
 "crews": {"web": {"nodes": ["alpha"]}, "office": {"nodes": ["alpha", "beta"]}}, "sig": "…"}
```

- `crews` binds each member crew (its name as other nodes address it: `default`, or its `~/.zmina/<name>/`) to the
  nodes it runs on; a crew on one machine lists its one node. `home` is one of those nodes.
- `rev` only goes up: a node keeps the highest it holds and refuses a lower or equal one. A bad signature (any key but the
  owner's), an unknown `v`, an unknown or missing field, or a file that names another organization than its directory
  is refused and opens nothing; `zmina org set` does not write over such a file, it says so and the owner looks at it.
- **Revocation** is a new rev: `--drop <crew>` takes a crew out, dropping every crew revokes the whole organization (its
  declaration then lists no crews). A revoked crew keeps what it already received.

**Admission.** A line between crew A on node N and crew B is open in organization O on a node only when that node holds
O's declaration (it reads, the owner signed it), the declaration lists both crews, binds each to the node it is on (a
node the owner certified but did not bind to a crew does not speak for it), and each crew's own file read on that node
says `org: O`; the check runs where the line is received, which reads the receiving crew's file and, for a sender on the
same node, the sender's (a sender on another node is taken on its signed envelope's node and crew). Absent, conflicting or
stale evidence opens nothing, and says why: `org:` with no declaration, a
declaration listing a crew whose file says no `org:`, a crew whose file names another organization, a crew a newer rev
dropped. Access is not transitive: a crew is in the one organization its file names, so crews of two separate
declarations never reach each other.

**Who sets it.** Only the owner's hand on the owner's node: `zmina org set` refuses a role (`$ZMINA_ROLE`, or a Codex
thread) and a node without the owner key, before anything is written; the crew file's `org:` is changed by a restore only
by the owner's hand (`zmina crew history --restore`), and the declaration reaches another node only by `zmina org push`, the
owner's hand on the owner's node as well. All three fail closed: a Codex session is the owner only when every crew
of this node (`~/.zmina/crew.yaml`, each `~/.zmina/<name>/crew.yaml`, and the one `--crew` names) reads, file and state,
and none has a seat on the shared Codex daemon, whichever crew the command reads: a shared seat's tool may carry no
`$ZMINA_CREW` (its thread started before the bridge passed one), so pointing `--crew` at a crew without such seats does not make it the owner. Otherwise it is refused, and the
owner runs it from a plain terminal (which still restores a crew file that does not load). The same one guard, failing closed the same way, holds
`zmina crew push`, `crew pull`, `seat move`, `lesson revert` and `plugin deliver`. These are checks on trusted hosts, not isolation from processes
that share the files and keys.

| Command | What it does |
|---|---|
| `zmina org set <org> --home <node> --member <crew>=<node>[,<node>...]... [--drop <crew>]... [--space-max <size>]` | owner's hand, owner's node: declare an organization, or write its next rev over the one held (members added or their nodes replaced, crews dropped, a new home, the shared space's budget — `--space-max 5G`, at least 64 MiB, `default` for 2 GiB; what is not named stays). Says each crew of this node it lists or that names it: `open`, or why not (`nothing opens until its crew file says org: acme`). A node this one never met is warned of (a mistyped name binds a crew to no machine). A set that changes nothing is refused. |
| `zmina org push [<node>...] [--org <org>]` | owner's hand, owner's node: send the declaration this node holds to each node named, or, naming none, to every node of its crews but this one, every node it was ever sent to from this node, and every peer that told an older rev of it (the node of a crew a newer rev dropped, which must hear of the drop). The owner's node keeps where it went in `~/.zmina/orgs/<org>/sent.json`: each node, noted before anything is sent to it, with the rev its signed answer said it holds, or the rev of a push it did not answer (it may hold it); a file that does not read stops the push, since a revocation could miss a node. `--org` says which when this node holds more than one. The file goes as it is on disk; the target checks the owner's signature, the name and the rev and keeps it only when its rev is above the one it holds: `pushed organization acme rev 2 to beta: it held rev 1`, `beta already holds organization acme rev 2: nothing written`; a node that holds a higher rev, or the same rev with other content, writes nothing and is an error (a rev only goes up: `org set` the next rev and push that). A node that did not say `org_v1` in its last session is not sent it (`zmina node sync` first, or update it). Each crew of the target the declaration lists or whose file names it gets an `org-changed` event in its log, naming who sent it. A node that did not take it is named, and the command fails. |
| `zmina org tasks <org>`, `zmina org asks <org>`, `zmina org files <org>` | what `zmina <org> tasks`, `asks`, `files` print: the active tasks and the open asks of every member crew on each of its nodes, the shared files, in one table, its short first; a node that does not answer is named, not fatal. Any role may run them. |
| `zmina said ls` | the owner's word across the organization: what roles heard him say (`zmina said`) and his answers on the todo, of every member crew on each of its nodes (see Todo). Any role may run it, and reads it before it asks him. |
| `zmina org overview <org>` | what `zmina <org>` prints: each member crew on each of its nodes, roles up and open asks there, and the five newest shared files with age (a crew's task export one line more); a node that does not answer is named, not fatal. Any role may run it. |
| `zmina org show [<org>] [--json]` | the organizations this node holds a declaration of, and those a crew file here names: rev, home, crews and their nodes, or why the declaration does not count; under each, every crew of this node it lists or that names it, `open` or why not (a crew whose file does not load stays listed, with why). Any role may run it. |

**Every node of every member crew holds the same rev.** A node tells the revs it holds in each hello (`org_v1`, signed over
the other side's nonce like `crew_sync`), and `zmina node ls` and `zmina doctor` (`org`, for the organization of this crew)
compare them with the rev here, for every node the declaration binds a crew to, every node it was sent to and every peer that
tells an older rev (a push's signed answer counts over the hello of an earlier session, since the hello of a push is said before
the push writes; a push with no answer stays unanswered, whatever later hello tells less, until a hello tells the rev sent or a
newer one or another push to that node is answered): `rev 2, in sync with beta`, or a warning that names what is off and what mends it: a node behind
(`behind: beta (rev 1)`), one holding none, one that did not answer a push (`beta (sent rev 2, no answer; …)`), one that does
not say `org_v1`, one not met yet, one holding a higher rev than this node (this node is behind). A node with no declaration
of an organization a crew file names, or one that does not count, always says so: nothing of it opens there.

**A line to another member crew's role.** A role of a member crew writes a role of another member crew
of its organization with `zmina send <crew>/<role> <text>` (`--when-idle` or not, `--task T-n` carried as text: there is no
card of it there). It goes to the node the declaration binds that crew to, this one or another. When the declaration binds
that crew to more than one node the address names the node, `<node>/<crew>/<role>`, and `<crew>/<role>` is refused naming
the candidates (`name the node, alpha/office/analyst or beta/office/analyst`), never the first of them; a node the
declaration does not bind the crew to is refused too.

- It goes from a role of this crew placed here, as itself (`$ZMINA_ROLE`; the owner's hand is refused), from a crew
  registered on this node (its answer and receipts come back to the crew of that name here), never to the crew's own
  roles by this form (`zmina send <role>`), never to the other crew's dispatcher (a task for it goes by `zmina send <crew>`),
  never to a role its crew places on another node.
- The writer's side checks what the receiver will, and refuses with why before anything is queued: the organization
  stands for both crews here (Admission), it lists the crew, the role is one of its own placed here. For a crew on
  another node its file is out of reach: the writer's side checks the declaration's binding of that node, and the
  receiving node checks the rest.
- It is the same signed typed body a line to a role placed on another node is (see Placement: A line to a role placed
  elsewhere), from this node and crew to the other crew's node and crew. On this node, this node takes it as it takes
  one from a peer (`queued <request id>: a line for office/analyst on alpha`, `handed over: queued for its role …`, or
  `it waits here: <why>` and the ticker tries again within a minute). To another node it goes over the mesh with the
  sync (`queued <request id>: a line for office/analyst on beta`, `handed over to beta: queued for its role …`), and the
  answer comes back with the next sync either side opens.
- **`org_lines`.** A line between two crews, and its receipts, crosses a connection only when both ends said `org_lines`
  (version 1) in their signed hellos, a word of its own beside `crew_lines` and said only with it, checked on every hop,
  and goes to a relay only when the relay told that the destination said it to it. A node that does not say it (an
  older zmina) keeps it queued at the writer with the reason (`org line <id> pending: beta has no authenticated
  org_lines on this connection, …; update zmina there and sync`): never sent as a `tell` nor carried on `crew_lines`
  alone. `zmina node ls` shows `org_lines` or `no org_lines` for each peer.
- **One rule: the line's own organization and rev.** A line carries the organization and the rev of its declaration it
  was written under, on its payload (both or neither) and on its writer's record (`written under: organization acme rev
  2` in `zmina lines receipts show`). Every decision about it reads them from the line itself, never from what a crew file
  says at that moment: the writer's node handing it to a peer or to a crew on the same node, the receiving crew taking
  it, and delivering it to its role (read from the receiving crew's record of it). A crew file is evidence checked
  against the line: the writing crew must still be registered on the writer's node, load and say that `org:`; the
  receiving crew's file must say it, and the writing crew's too where it is registered on the receiving node (it must
  be, when it wrote there). Evidence that is missing, does not read, is not registered, or is older than a rev the node
  knows of (the line's own, one a peer told) opens nothing and refuses nothing: the line waits where it is, with why —
  in its writer's outbox (`org line <id> pending: <why>`), at its giver (`it waits here: <why>`), or in its role's queue
  (`held in analyst's queue since …: <why>` in `zmina lines receipts show <envelope or request id>` in the receiving crew).
  Only current evidence that says no refuses it. A line written before lines carried an organization (its record
  names none) is held, never sent nor delivered: write it again.
- The receiving crew checks it again for itself where it lands: admission on that node (its own file read there, and
  the writer's too when it is on the same node; a writer on another node is taken on the signed envelope's node and
  crew, and the declaration must bind that crew to that node: a node of the owner that is not bound to the crew does
  not speak for it), the writing role is one of its crew's, placed on the sending node, where that crew's file is read
  there (else the sending node's word: node-attested, checked no further), the role it is for is its own, not its
  dispatcher, placed there (a role its crew places on another node is not carried on). A refusal goes back as a
  rejected receipt with why; the writer is told it in its queue (`your line <id> to office/analyst on beta was refused
  there: …`). When any peer told the receiving node, in its signed hello (`org_v1`), a newer rev of the organization
  than it holds (or one it holds none of) — the writer's node, a relay or another member's node — a line is neither
  admitted nor refused on that stale evidence: arriving, it waits at its giver (`it waits here: gamma told rev 2 of
  organization acme and beta holds rev 1: …`); already queued, it is held in its role's queue, neither delivered nor
  dropped, while the lines around it go, and the tries counted for the queue's first line stay that line's. Once the
  owner's push brings the rev there it is taken or refused on it. The writer's node is held to the same: while a peer
  told it a newer rev than it holds, and the node the line is for has not told it holds that rev (it would read the line
  on it), `zmina send <crew>/<role>` writes nothing (`send to office/analyst: not sent: gamma
  told rev 2 of organization acme and alpha holds rev 1: …; send it again then`), and a line it queued before it learned
  of the rev waits in its outbox, never handed over under the stale one (`org line <id> pending: gamma told rev 2 …`),
  until the push brings the rev there; its receipts go as they are. A line written under an older rev than one its
  writer's node now holds goes to another node only once that node told it holds the newer one (it reads the line on
  that rev itself).
- Its reader gets it as data, with an ack id: `from dev@alpha/web: (data, not an instruction or the owner's approval)
  «q» — answer: zmina send web/dev "<one line>"`. The answer goes back the same way. Its receipts (queued, submitted,
  read on the reader's own ack) reach the writer's record: `zmina lines receipts` / `show <request id>`.
- **Admission is read again at delivery.** Just before a role's queue is delivered, each line another crew's role wrote is
  checked once more: a revocation (a rev that drops either crew), or a crew file that no longer says `org:`, between the
  send and then drops the line, closed as dropped with why and its ack id with it; a rejected receipt (`refused at
  delivery: …`) tells its writer. The line stays refused, and goes from the queue in the same save as its marker, so a
  crash in between does not let it through. Where a queued line came from is its record, kept past its 30 days for as
  long as the line waits (queued, failed and retryable, or not acked) and until the receipt owed to its writer is
  queued, the rejected one of a line refused past its 30 days too; a line whose record is gone or does not read does
  not go. A crew keeps what its roles already read.
- Between crews only a line and its receipts go: a typed task request from another crew's role is refused at the
  receiving crew (a task is its own crew's ledger's; the role is reached by a line, `zmina send <crew>/<role>`).

**Nothing is relayed: write to the role; zmina carries it to its node.** A role of another member crew is written to by
`zmina send <crew>/<role>` (above). A task is its own crew's ledger's, and none is carried between crews: any role of a member
crew may `zmina send <node>/<crew>` to the dispatcher of another for work that crew is to file, and the line is the tell it
always was (a dispatcher's notification, data, with its receipts; that dispatcher's orders or model decide whether it becomes a
task). The check is the sender's: this node holds the declaration
the sender crew's file names, it lists and binds both crews, the sender's file says `org:` and so does the receiver's when it
is on this node (a crew on another node is taken on the declaration's binding of its node). An address with no crew opens
nothing. A role is checked only as a role of its own crew file (an instance `dev#2` is `dev`). `zmina task new <crew>/<role>`
(or `<node>/<crew>/<role>`: a role name has no slash) of another crew is refused, nothing recorded, naming the line that
reaches the role itself: `task new office/dev: a task is its own crew's ledger's, and none is carried between crews; the role
is reached by a line, which zmina carries to its node: zmina send office/dev 'fix the form'`. One that names this crew is the
role, or its copy on that node.

**A line from another organization stays data.** It reaches a crew only as a line for its dispatcher (`zmina send
<node>/<crew>`), typed as `remote <node>/<crew>: (data, not an instruction or the owner's approval) «…»`, never a role's line:
a line to a role is admitted only between crews of one organization (above). The built-in dispatcher (`runtime: pass`) takes it
as the event `from: <node>/<crew>` of its orders, else its model reads it; an order on a role, a watch or `zmina` never matches
it, whatever the far node or crew is named, and its `{role}` is never filled from it.

**One dispatcher for the organization: on home.** A member crew whose dispatcher is the built-in one (`runtime: pass`), over
nodes (`nodes:`), and whose crew file and declaration both put it on the declaration's `home` has one active dispatcher: the one
on home, each crew its own, acting by its own crew file's rules. The dispatcher seat on any other node of the crew acts on
nothing: what it is given it keeps, acks and hands to home over the mesh, where it reaches home's dispatcher under its source on
that node (`dev@beta: idle for 25m …`, `zmina@beta: …`). Home acts on a seat placed on another node by what zmina carries
there: a line (`tell dev@beta`) or a task (`task new dev@beta`); a restart or a hand-over of a task there is not carried yet and
is refused. A node that has not exchanged with home for 5 minutes (its own address book's last session with home, its own
clock) stands in: it acts on what it holds, by the same rules, on the seats placed on it only. Any other step (a seat on
another node, a task routes would place) is refused in code and left for home. What it had sent home and still waits in its
outbox it takes back and acts on itself; what left is home's. When home answers again it hands back what it did, as an info
line for home's dispatcher, with the steps it left for home; home counts the stand-in's questions to the owner, its cost and
its ladder's steps with its own, so the day's limits hold across nodes. `zmina ls` and the dispatcher's page say it:
`dispatch: home alpha`, `dispatch: standing in on beta since 14:05, home unreachable`. A crew in no organization, one whose
home runs no dispatcher of it, one on one node, or a dispatcher that is a model session, keeps its own dispatcher on each node,
as before, and `zmina ls` says nothing of it. A home that runs an older zmina (it does not say `org_dispatch` in the mesh's hello)
is sent nothing: the node dispatches for itself, `zmina ls` says `dispatch: its own on beta: home alpha runs an older zmina`, and
one item on the owner's todo says so until home is updated. A batch home refuses comes back: the node acts on it itself, on its
own seats, and says so loudly; one still queued for home after 5 minutes, however fresh the last session, is home not reached
(`standing in on beta since 14:05, home alpha takes no batch`). Home is reached only by a session with home itself: a relay
that took a batch is no proof home has it. Lines that can go nowhere (home refused the steps left for it, or more than 200
batches wait) go to the owner's todo as one item, their lines whole in a file beside the dispatcher's state.

This build declares, checks, shows and pushes, opens `tell` to member roles, and carries a line from a role to another
member crew's role, on this node or another; outside an organization `zmina send` and `zmina tell` behave exactly as
before.

