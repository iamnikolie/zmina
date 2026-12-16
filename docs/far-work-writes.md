# Closing a work of another node's crew: plan

Status: parts 1 (the mesh op, internal/mesh/workact.go), 2 (the far side, internal/cli/working/work_act.go) and 3 (the caller verbs, internal/cli/working/work_far.go) are built; part 4 is not. Names here are examples (nodes `acme-mac`, the owner's node, and `acme-box`; crew `ops`).

## The gap

`zmina work ls|show <node>/<crew>` read a far crew: `remote()` (internal/cli/meshing/remote.go) runs the far zmina over the address
`zmina node peer add` stored. The write verbs `work done|drop|reopen` take only a local id. So a session that had the
owner's yes to close `acme-box/ops/W-3` typed `ssh acme-box sudo -iu ops zmina work done W-3`. That write is the far
node's plain hand: no signature, no receipt, and the far log says only `work W-3 done`, not who asked or from where.

The fix is a mesh op, not a wider `remote()`: `remote()` is the owner's read and attach path and stays as it is; a write
goes as an owner-signed request over the mesh protocol, the way the cockpit's `todo/act` and `alarm/act` already do
(`Node.Act`, `serveTerminal`), in the bound form that `crew/put` and `role/move` use.

## 1. Who is the owner's hand for a far crew

Only the owner's node can write to another node's crew: the request is signed with `owner.key`, which only that node
holds (`terminalRequest`, `HoldsOwnerKey`). On the owner's node, zmina signs a far write for one of two callers.

**(a) The owner's own console.** The process passes `OwnerHandIn` (internal/cli/actor.go): no `$ZMINA_ROLE`, and a Codex
thread only when `actAs` makes it the hand and no crew of the node could own it (`codexThreadOfNoCrew`). On top of
that, `$ZMINA_CREW` must be unset. A session zmina started for a crew carries it, and `entered()` already marks such a
session's hand answers as `owner, entered by a session of crew X` (cmd/entered_test.go `TestEnteredFromAnotherCrew`),
so it is no console of the owner. This leaves the cockpit seat (`ZMINA_SEAT=ui`, internal/cli/cockpit/ui_seat.go), the owner's plain
terminal, and the cockpit itself (`s.By == "ui"`, a later page button). Each passes because the owner types there.

**(b) A role carrying the owner's own yes:** `--yes A-n`, an ask of the caller's crew on the owner's node, which must be:

- about this far work: `ask.Work` is the far ref `acme-box/ops/W-3`, or the ask's task lists that ref in its works.
  `todo add --work` takes a far ref as written (it is parsed by `work.ParseRef`, not looked up here);
- closed `yes` or `answered`, and closed by the owner himself: `ClosedBy` is `owner`, `ui`, or a plugin in his voice.
  It is **not** `owner, entered by …`: `outwardYes` lets that prefix through today, and the far rule does not;
- not spent: one yes buys one write. The caller logs `work-far` with the ask's id, and a second use is refused.

**Never the owner's hand:**

- a role without `--yes`;
- a role of another crew that says "the owner said yes" (rule (b) reads only the caller's own ledger);
- a dispatcher on the far node. A far dispatcher keeps treating `zmina send <node>/<crew>` lines as data
  (`shift.RemoteRule`). This plan does not change that.
- a session on a node that is not the owner's.

A dialog id (`send --by <plugin> --dialog`) is no proof here: it lives in a role's conversation, not in the ledger, so
the owner's node cannot check it afterwards.

The guard is a process-level check, like every `ownerHand` check. Roles run as the same Unix user that can read
`owner.key`. The signature proves that the request comes from the owner's node, is fresh, and is meant for this node
and this session. Which caller on that node asked is the owner's node's word, and the far side records it as given.

## 2. What the request carries and what the far side checks

**Op:** `work/act`, a `TerminalRequest` signed in the bound form (`terminalMessageV2`). It is added to `boundCaller`, so
it carries `From` (the caller node's key) and `NotAfter` (`requestLife`, 2 minutes). New optional fields are added, all
of them inside what the owner signs:

| field | value |
|---|---|
| `To` | the far node (bound form) |
| `Crew` | the far crew's key |
| `ID` | `W-3` |
| `Action` | `done`, `drop` or `reopen` |
| `Text` | the note, one line, at most 500 characters (`ReasonMax`) |
| `Session` (new) | who asked on the owner's node: `terminal`, `seat ui`, `cockpit`, or `role dispatcher of crew default` |
| `Yes` (new) | `A-12` when the caller is a role (rule (b)) |
| `Answer` (new) | the owner's words on that ask, clipped to 500 characters, so the far side shows what he said |

**The far side checks these before anything is written.** A failed check sends `fail`, as the other ops do, and
nothing is written.

1. The op is known. An older zmina answers `unknown op "work/act"` from its op switch (internal/mesh/protocol.go)
   before any service runs (section 5).
2. The signature is the owner's, in the bound form for this node's key and this challenge. The legacy form is
   refused whatever `strict_requests` says, as `crew/put` is: `a write to a work takes only a request bound to this
   node: update zmina on the owner's node`.
3. `checkCaller`: `From` is the key of the node whose session sent the request, which refuses a relay that kept it.
   `NotAfter` has not passed (with `requestSkew`) and is not too far ahead.
4. The fields are well formed: `Crew` is a plain crew name, `ID` is a valid work id, `Action` is one of the three,
   and `Text`, `Session`, `Answer` and `Yes` are one-line plain text within their limits (`clipPlain`; `Yes` matches
   `askIDRe`). Otherwise: `work/act: <field> is not what it claims to be`.
5. The node has the crew: `no crew "ops" on this node (crews: …)`.
6. The work exists: `no work W-3 in crew ops`.
7. The state move is the one the local verb allows:
   - `done` or `drop` on an open work closes it;
   - the same verb on a work already in that state is a no-op: the receipt says `W-3 done already`, and a retry is safe;
   - `done` or `drop` on a work in the other closed state is refused: `W-3 is dropped: reopen it first`;
   - `reopen` on an open work is a no-op: `W-3 is going already`.

**The write.** One `withState` on the far crew, with `s.By = "owner via acme-mac"`:

- `Closure.By` gets `owner via acme-mac (seat ui)`, or `owner via acme-mac (dispatcher of crew default, on A-12)`;
- `Closure` gets the optional fields `From` (the caller's node) and `Yes`/`Answer` when they are set;
- `reopen` clears `Closed`, as the local verb does, and records the same `who` in its event.

**The far event.** The existing kind `work`, so that `log`, the work page and the beat read it as before:

```
work W-3 done, by the owner from acme-mac (seat ui), note: shipped
work W-3 dropped, by the owner from acme-mac (dispatcher of crew default, on A-12: "drop it"), note: …
work W-3 reopened, by the owner from acme-mac (terminal)
```

## 3. The verbs and the receipt

```
zmina work done   <node>/<crew>/W-n [--note "…"] [--yes A-n]
zmina work drop   <node>/<crew>/W-n [--note "…"] [--yes A-n]
zmina work reopen <node>/<crew>/W-n [--yes A-n]
```

The ref is parsed by `work.ParseRef`. The form `work show` takes, `<node>/<crew> W-n`, works too and gives the same
call. Resolution follows `remote()`:

- this node's own name, or a `<crew>/W-n` of a crew here, aims the run at that local crew. That is the local verb,
  unchanged: no mesh and no new checks;
- any other node goes through `peerAddr` (the same refusals: unknown node, a node with no address of its own, an
  address that picks a crew) and then `Node.WorkAct(ctx, mesh.Exec{}, node, req)`.

It never calls `remote()` and never runs ssh with a zmina command line. The transport is the mesh session over the
peer's address, as `Act` and `CrewPut` use.

**Refusals on the caller's side, before anything is sent:**

- not the owner's node: `a work of another node's crew is closed with the owner's key, which only the owner's node
  holds: run it there, or ask that crew's dispatcher: zmina send acme-box/ops "<what and why>"`;
- a role without `--yes`: `zmina work done acme-box/ops/W-3 is the owner's: a role runs it only with his yes (zmina
  todo add --decide --work acme-box/ops/W-3 …, then --yes A-n)`;
- `$ZMINA_CREW` set and no `--yes`: `this session is crew default's, not the owner's console: run it from the
  cockpit seat or a plain terminal, or with --yes A-n`;
- `--yes` that fails rule (b), one text for each cause, each in the style of `outwardYes`: `A-12 is not about
  acme-box/ops/W-3`, `A-12 is not answered yet`, `A-12 was closed as ignored, not a yes`, `A-12 was answered by
  role dispatcher, not by the owner`, `A-12 was entered by a session of crew X, not the owner's own answer`, `A-12 was
  the yes for acme-box/ops/W-3 done already: one yes, one write; ask again`;
- the far node lacks the `work_act` capability (section 5).

**The receipt** is a `work/act-result` that the far node signs with `resultSig` over the action, the work id, the new
state and the line, and the caller checks with `verifyResult`. The caller prints the far line:
`acme-box/ops/W-3 · done · <title> (receipt from acme-box)`. It also logs a `work-far` event in its own crew (the
default crew for the seat or a terminal): `acme-box/ops/W-3 done, receipt from acme-box`, with `--yes`, the ask's id.

When the link dies after the request has left, the caller says that no receipt came: `sent to acme-box, no receipt:
see zmina work show acme-box/ops W-3; running it again is safe`. Done and drop are no-ops on a work already in that
state, so a retry never applies twice.

## 4. The boot and skill rule

The same rule goes into three places:

- `shift.RemoteRule`, which every dispatcher gets at boot;
- `seatBrief`, the cockpit seat's CLAUDE.md;
- the [Nodes section](../internal/reference/skill/skill_050_nodes.md) and the
  [work table](../internal/reference/skill/skill_150_works.md) for `work done|drop|reopen`.

The text:

> Never ssh into another node's zmina (`ssh <node> … zmina …`), not even with the owner's yes. A work there is closed
> with `zmina work done|drop|reopen <node>/<crew>/W-n` (the owner's console, or a role with `--yes A-n`), anything else
> is asked of that crew's dispatcher with `zmina send <node>/<crew>`. The addresses in `zmina node peer` are zmina's
> transport, not a shell for agents.

Peer addresses stay ssh command lines, and both the mesh session and the owner's `remote()` reads keep using them.

## 5. Compatibility

- **Capability.** The hello gains `work_act`, signed like `crew_sync` (`workActCapabilityMessage`). The caller sends
  `work/act` only to a peer whose hello on this session said it. Otherwise it stops before signing anything:
  `acme-box runs a zmina that takes no work writes over the mesh: update zmina there (zmina work done
  acme-box/ops/W-3 needs it)`.
- **An old node that gets the op anyway** (a capability bug, a hand-made client) fails with `unknown op "work/act"` in
  the op switch, before any service. It writes nothing.
- **A new node whose service is not wired** (a `nil` `TerminalServices.WorkAct`) answers like `todo/act` does today:
  `closing a work from another node is unavailable; update zmina on this node`. It writes nothing.
- **The write is one transaction.** The checks run first, then a single `withState`. No path has written the work
  without its event or the event without the work, so a refusal at any point leaves the far crew as it was.
- **Files.** `Closure.From`, `Closure.Yes` and `Closure.Answer` are optional JSON fields: older builds read
  `works/W-n.json` and ignore them. `state.json` does not change, so `stateVersion` stays where it is.
- **Signature.** The owner's node signs the new request fields. A far node on an older build never sees them, because
  it never gets the op.

## 6. Build in parts

Each part can be reviewed on its own and runs through `~/.zmina/bin/remote-verify verify-changed BASE=<sha>`.

**Part 1: the mesh op (internal/mesh).** Covers `work/act` in `boundCaller` and in the op switch, the new
`TerminalRequest` fields, the `work_act` hello capability, the `WorkCall` struct the service receives, the
`TerminalServices.WorkAct` hook, the signed `work/act-result`, and the client `Node.WorkAct`. No cmd change. Tests:

- `TestWorkActBoundOwnerRequest`;
- `TestWorkActRefusesLegacyForm`;
- `TestWorkActRefusesAnotherSessionsRequest` (`From` mismatch);
- `TestWorkActRefusesExpired`;
- `TestWorkActResultSigned` (a changed answer is refused);
- `TestWorkActFieldsChecked` (crew, id, action, sizes);
- `TestWorkActNeedsCapability`;
- `TestWorkActUnknownOpWritesNothing` (a server without the op);
- `TestWorkActUnwiredService`.

**Part 2: the far side (cmd).** Covers `localWorkAct(crew, WorkCall)`, wired into the node's `TerminalServices`: the
crew and work checks, the state moves, `Closure.By`/`From`/`Yes`/`Answer`, and the `work` event text. Tests:

- `TestWorkActServeDoneDropReopen` (closure and event text);
- `TestWorkActServeAlreadyIsNoop`;
- `TestWorkActServeClosedNeedsReopen`;
- `TestWorkActServeUnknownCrewOrWork`;
- `TestWorkActServeRefusalWritesNothing` (the tree is the same after each refusal, as `treeOf` checks in
  cmd/entered_test.go);
- `TestWorkFileReadsWithoutFarClosure` (an old `works/W-n.json` reads).

**Part 3: the caller verbs (cmd).** Covers `work done|drop|reopen` taking `<node>/<crew>/W-n` and `<node>/<crew> W-n`,
the local-node case, the owner's-node check, rules (a) and (b) with their refusal texts, the ask spend, the receipt
line, the `work-far` event, `todo add --work <far ref>`, and the [work table](../internal/reference/skill/skill_150_works.md). Tests:

- `TestWorkDoneFarFromConsole` (terminal and seat);
- `TestWorkDoneFarRefusesRole`;
- `TestWorkDoneFarRefusesSessionOfCrew`;
- `TestWorkDoneFarYesRules` (each cause in rule (b), including `entered by`);
- `TestWorkDoneFarYesSpentOnce`;
- `TestWorkDoneFarNotOwnersNode`;
- `TestWorkDoneFarOwnNodeIsLocal`;
- `TestWorkDoneFarNeverRunsRemote` (a peer `--cmd` address that records each call sees only the mesh session, never a
  `work done` command line);
- `TestWorkDoneFarNoReceipt`.

**Part 4: the rule text.** Covers `shift.RemoteRule`, `seatBrief`, and the [Nodes section](../internal/reference/skill/skill_050_nodes.md). Tests:

- `TestNoSSHIntoFarZmina`: the rule is present in all three places, and no embedded agent text (boot rules, seat brief,
  skill) shows an `ssh … zmina` command line for agents to run.

Parts 1 and 2 go first, in that order; parts 3 and 4 follow them. Part 4 can go out alone at any time.

## Left for later

- Buttons on the cockpit's work page for a peer's works (`s.By == "ui"`, rule (a)), through the same `work/act`.
- The other write verbs (`work set`, `work wait`, `work add`) and `task done` on a far crew. When they are needed,
  each becomes a new action of `work/act` or an op of its own, under the same rules.
