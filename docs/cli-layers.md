# The command line in layers

Status: steps 0, 1 and 2 are in (`internal/cli` with the run core: crew, shift, state, stores, actor, process table; `clitest`; the `reading` area). Step 4 has begun: `sim` (`internal/cli/simulate`), `learn` (`internal/cli/learning`) `doctor` with zmina's upkeep (`internal/cli/checkup`) what a crew spends (`internal/cli/spending`) the owner's rules and criteria (`internal/cli/ruling`) the work with its merge loop (`internal/cli/working`) the runtimes the roles run in, with their hooks and plugins (`internal/cli/running`), what waits on the owner: the to-do, decisions and the parked list (`internal/cli/asking`), the tasks with their reviews (`internal/cli/tasking`), show and doc (`internal/cli/showing`), zmina ui with its chat, terminals and plain words (`internal/cli/cockpit`), and the shift itself: init, ls, up, down, restart, peek, attach, the ticker and its units, watches, rotations, the state and its lock (`internal/cli/shifting`), and the crew file and its seats: its versions, push and pull, its clone shared over git, a seat added, changed, merged, placed or removed (`internal/cli/crewing`), the lines a crew's roles are sent on this node: lines and their queue, acks, said, notes, reminders, alarms and sleep (`internal/cli/messaging`), and the mesh: the node, its certificates and peers, its sync and the courier, a role moved, taken, hopped or twinned to another node, the organization with its lines and dispatch, the shared space, and work and tasks across nodes (`internal/cli/meshing`) are areas. The beat (`zmina tick`) stays in cmd: it runs every area's work in its order, which is composition. The move lands in steps, each one a pull request with every test green and no change in behaviour.

## Why

`cmd/` is one Go package: about 59k lines of code in 236 files, 332 test files, and the embedded texts. Every command
is a method on `*app`, and every file can call every other. Of its 119 file groups (`task_*.go`, `ui_*.go`, ...),
105 call one another in one cycle. An agent that changes `zmina task` has no edge to stop at: it reads, greps and
tests the whole package, and a helper it needs may live in any of 236 files. New code follows the same path, so the
tangle grows.

The target: an agent that works on one area reads that area's package and the layers below it, and nothing else.
The layers are checked by a test, so the tangle cannot come back.

## The layers

Top to bottom. A layer imports only layers below it.

| Layer | Where | What it holds | Imports |
|---|---|---|---|
| entry | `main.go`, `cmd` | `Execute`, the root command, the version; adds every area's commands | areas, `cli` |
| areas | `internal/cli/<area>` | one package per area of commands: flags, arguments, output, calls into the layers below | `cli`, domain, base |
| run | `internal/cli` | `App`, one run of the command line: its writers, which crew file, the state lock and its transaction, exit codes, metering, the area registry, the seams tests replace. Small: nothing an area alone needs | domain, base |
| domain | `internal/<subject>` (exists) | the logic, one package per subject, facts taken as arguments where it can; beside a pure package, its `*ops` sibling does the work with effects (`workops`, `orgops`, `rulework` exist), and the workflows more than one area or the ticker runs live there too: close a task, move a review on, reconcile messages, file a scout task. They take a shift or ledger already locked and never lock it again | domain, base |
| base | `internal/txt`, `fsx`, `tmux`, `events`, ... | small shared tools | base |
| texts | `internal/reference` | the embedded `zmina skill` sections and the role texts (planner, dev, reviewer) | nothing |

Rules, each one checked by `internal/cli/layers_test.go`. It parses imports with go/parser (ImportsOnly), every Go file
included (slow and platform files too), no `go list`, no subprocess; its rule predicate has its own small tests of
allowed and forbidden edges. Every package is classified (entry, area, run, domain, base, texts, test fixture, tool) by
a table in the test; base is a fixed list (`txt`, `fsx`, `tmux`, `events`, `host`, `cron`), every other internal package is domain.

1. An area never imports another area. What two areas share goes down: into `internal/cli` when it is about the run,
   into an ops package of the domain layer when it is a workflow with effects, into a domain package when it is logic.
2. `internal/cli` imports no area and no `cmd`.
3. Domain and base import no area, no `internal/cli`, no `cmd`; base imports no domain. A test file may also import
   the domain below its own layer (fsx's tests read every store).
4. Production code never imports `internal/cli/clitest`.
5. Only `cmd` imports areas. An area's integration tests, its external test package (`<area>_test`), may import
   `cmd` to run the whole tree and their own area; nothing else imports `cmd`.
6. `cmd` holds no logic: the root, the version, composition (which area's commands hang where, aliases, help groups).

The checks turn on as each package moves, with a list of legacy edges still allowed in `cmd` that only shrinks. What
imports cannot show (that `internal/cli` stays small, that `cmd` has no logic) is kept by package comments and review.

## The areas

| Area | Commands | Today's files |
|---|---|---|
| `task` | task, tasks, criteria, claims, acceptance, handoff | task, tasks, claims, criteria, acceptance, handoff, reached, check, duties, owner, autonomy |
| `review` | none of its own: review is a workflow that task close and the ticker both run | review goes to `internal/reviewops` |
| `work` | work, after-merge, worktree, plan, loop, coord | work, after, worktree, plan, loop, placement, coord, execution |
| `rules` | rules, route | rules, route |
| `crew` | crew, roles, seat, source, space, by-name lines | crew, roles, seat, source, space, alias, byname, entry, register, setby |
| `shift` | up, down, ls, attach, ticker, tick, watch, retire, rotation | shiftctl, tick, ticker, launchd, systemd, watch, retire, rotation, attach, screen, terminal, procs, lock, sys, runtool |
| `asks` | todo, remind, later, decisions, said, note, ack, lines, messages, tell | todo, remind, later, decisions, said, note, ack, lines, messages, tell, noise |
| `mesh` | org, node, peer, push, remote, move, hop, roam, twin, courier, far, lead, pass | the same |
| `spend` | usage, limits, budget, pace, flow, morning, report, scout, benchmark | the same |
| `learn` | learn, lesson, memory | the same |
| `doctor` | doctor, kit, versions, disk, gocache, retention, recovery, onboarding | the same, panic, filestat |
| `lean` | read, map, skill, help, doc, explain, plain, show | the same |
| `sim` | sim | sim |
| `runtime` | plugins, chat, codex, antigravity, context, hooks, inbox, transcript, log | the same, hookrecord, turnend |
| `ui` | ui, connect, login | ui, connect, login |

Today's sizes: `mesh` 10k lines, `crew` 7.6k, `work` 5.2k, `ui` 5.2k, `task` 5k, `asks` 4.9k, the rest under 3.5k.
The table is provisional. Declarations are placed by what they do and who calls them, not by their file's name:
`roles.go` holds tick orchestration, which belongs with `shift`. `mesh` and `crew` split along what they are about
(the organisation and its nodes; moving a crew; a crew file; a seat), not at a size.

## What has to move first

442 declarations in `cmd` are used from an area other than their own. Each one gets a home before its area can move:

- about the run (which crew, the lock and its transaction, how a command prints and exits): `internal/cli`;
- a workflow with effects that several callers run (task close and the ticker both move reviews on; root wires message
  reconciling and scout tasks): an ops package in the domain layer;
- logic (a parser, a rule, a ranking, a store): the domain package of its subject, new or existing;
- used by one other area only, and belongs there: that area.

`internal/cli` must stay small: it is what every area reads. A method does not go there because today it has an
`*app` receiver or reads the ledger; that would keep the hub under a new name. The UI's login, sign-in and session
fields stay with the `ui` area, outside `App`.

## Go mechanics

- An area cannot add methods to `cli.App`. Each area has its own `type area struct{ *cli.App }`; its command
  constructors are methods on it. Embedding is not virtual dispatch: an `App` method never calls an area's.
- Registration: each command file's `init` adds a factory to its area's registry (`func(*cli.App) *cobra.Command`, a
  closure that wraps the same `*cli.App` pointer of the run in the area's type). The area exports one entry point,
  `Area()`, its `*cli.Registry`, that `cmd` composes. Factories, never built commands: every root is fresh. A
  duplicate path fails.
- Work an area does on the ticker's beat is registered by name (`Registry.AddBeat`); the beat calls
  `App.Beat(name, now)` in its own order, so the order stays in one place and no area imports the beat's. Doctor's
  checks that read other areas are registered the same way (`Registry.AddCheck`, `App.Check(name, ...)`). A name no
  area of the run registered is skipped (a root of one area's commands has no other area's work), and
  `cmd/areas_test.go` checks that every name the code calls is registered in the whole composition.
- `cmd` composes: it builds the root, asks each area for its commands, hangs them under their parents (`sys` gathers
  children from several areas), adds aliases, help groups and the pre-run hook.
- `sim` runs whole command lines through a fresh root. `cmd` puts its factories on the run: `App.Root` builds the
  whole tree over a run, `App.Wire` composes a run as cmd's own (version, `App.Compose`), so the simulated shift keeps
  its seams, stdin and a fresh root a command. An area registers a child of another area's command (`sys`, `task`, `seat`) with `Registry.AddUnder`; a command that
  runs on the crew an address names goes through `App.RunRemote` (the mesh's addresses: `meshing.Wire` sets the seams
  other areas reach the mesh through, `App.Remote`, `App.FarSend`, `App.SyncNode`, `App.HandAcross`, `App.TellCrew`).
- What a shift gets from areas still in `cmd` and from the mesh (its node, message reconciling, the other crews, the
  scout's tasks, duties, admitted lines) is composed by `cmd` through `App.Compose`; each piece moves down as its owner
  does.
- The version stays stamped at `cmd.version` and is handed to `App`.
- The run is shared by pointer: a command that copies its area's value to run another one quietly copies the run
  too (`App.Copy`), or the copy's writers become the original's.
- The lock and its transaction (`root.go`: lock, reread, unlock on panic, partial errors, flush, save, the final save
  error) move as one piece, unchanged.

## Protected paths

`internal/rule/accept.go` lists the paths a change to which is always the owner's (the rules engine and what it stands
on). A declaration that leaves one of them for another package goes to a file of its own there, and that file joins the
list in the same commit: `TestProtectedPathsExist` sees a file that is gone, not a function that moved out of one.

## Tests

- `internal/cli/clitest` holds what does not need the root: the sandbox, crew fixtures, fakes, and an executor that is
  handed a root constructor. It never imports `cmd`.
- The sandbox (`clitest.Main`: clears the live crew's and session's environment, its own HOME and tmux, no source
  gate, commits or syncs, a fixed free disk, subprocess re-entry) is a `TestMain` every new test package gets before its
  first test runs.
- An area's tests move with it. A test of its own commands and code is an internal test (`package <area>`) over
  `clitest.Run` with the area's commands. A test that also runs commands of other areas (todo, task, log...) is an
  integration test in the area's external test package (`package <area>_test`): it runs the whole tree through
  `cmd.NewRoot`, builds its runs with `cmd.Wire`, and reaches the area's internals and seams through the area's
  `export_test.go` (`learning.Over(run).LearnPass(...)`, `*learning.LearnSeat = ...`).
- The whole-tree fixtures (a node home, a far node reached through a helper process, the outbox, roles up in fake
  tmux and registry, the review crews, codex seats, a wait's clock) live in `clitest`, so `cmd`'s tests and the areas'
  integration tests share them. `clitest` cannot import `cmd`: the test package's `TestMain` hands it the tree
  (`clitest.UseTree(cmd.NewRoot, cmd.Wire)`), over which `clitest.Zm`, `clitest.Wired` and `clitest.TreeOver` run, and
  keeps the tree off the machine with `cmd.Sandbox` (the sweep in the beat, no login read).
- A fixture that reaches an area's internals stays in that area's tests (the mesh's worlds of two nodes, in
  `internal/cli/meshing`); the tests that build on it go with it.
- An area's tests that build on fixtures of an area still in `cmd` (the rules' and the work's tests, which run task and todo
  commands alongside) stay in `cmd` until those fixtures move to `clitest`; they reach the area through what it exports for
  composition (`ruling.Pass`, `working.Loop`, `working.LoopPass`, `running.Look`, `running.Deliver`, `asking.LedgerScan`, `tasking.ReviewStep`) and the seams on `cli.App`.
- Beats `cmd` still holds that an area's tests run (todo, plugin delivery) are registered by name like the areas'
  beats until their area moves.
- Tests that are about several areas at once, the hook lines (`hooks_contract_test.go`), by-name lines or aliases stay
  in `cmd`.

## Proof that nothing changed

Before the first move, `cmd` gets an inventory test: every command path, alias, parent, help group, hidden flag, flag
and default, written to a golden file. Each step must leave it identical. Alongside it, the hook lines, the by-name
resolution, alias forwarding, owner-only checks, the order of the `zmina skill` sections and the role texts, and the
exit codes of a set of representative calls. Each step runs remote-verify; the milestones (steps 2, 4 and 5) also run
the slow tests and the race detector. The test shards in the Makefile (`./cmd` is sharded by weight) are reset as
tests leave `cmd`.

## The steps

Each step is one pull request, `make verify` green, no change in what any command does or prints.

0. The safety net: the command inventory golden test (`cmd/inventory_test.go`, `cmd/testdata/commands.golden`) and
   `internal/cli/layers_test.go`, with `cmd` as the one package whose imports are not checked yet.
1. Texts: `cmd/skill_*.md`, `planner.md`, `dev.md`, `reviewer.md` move to `internal/reference` (`skill/`, `roles/`),
   embedded there, order kept.
2. Run layer, the riskiest step: name `App`'s small API first; move the lock transaction unchanged; `register` becomes
   per-area registries composed in `cmd`; `clitest` and the sandbox `TestMain`. Then one vertical slice end to end
   (`lean`: read, map, skill) with its own tests and a whole-root test, proving two roots keep separate flags, one run
   keeps one `App`, and fake transports and clocks still reach every new shift.
3. Ops: the shared workflows move down (`reviewops`, task close, message reconcile, scout), each exercised from both
   task close and the ticker.
4. The areas, leaves first, one per pull request: `sim`, `learn`, `doctor`, `spend`, `rules`, `asks`, `task`, `work`,
   `shift`, `runtime`, `crew`, `mesh`, `ui`. Each one's shared declarations go down before it moves.
5. `cmd` keeps the root and composition; the legacy list in `layers_test.go` is empty; AGENTS.md and CONTRIBUTING.md
   say how to work in it.

Test helpers follow the code: `cmd/helpers_test.go` (zm, testCrew, fakeClaude) becomes `internal/cli/clitest`, used by
every area's tests.

## Working in it afterwards

- A new command goes into its area's package and registers from its own file.
- A helper two areas need goes down a layer, never sideways.
- `go list -f '{{.ImportPath}}: {{.Doc}}' ./internal/...` stays the map: each area's package comment says what it
  holds.
- AGENTS.md says this in five lines and points here.

## Risks

- A move of many files conflicts with every open branch. Each step lands only while no other zmina task branch is
  open (AGENTS.md).
- Unexported names become exported to cross a package line. The test of rule 1 keeps the export from turning into a
  side door between areas.
- Tests that reach into private state of another file move with it or go through `clitest`; a test that cannot is a
  sign the code belongs in the same area.
