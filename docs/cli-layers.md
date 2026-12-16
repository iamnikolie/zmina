# The command line in layers

Status: plan. The move lands in steps, each one a pull request with every test green and no change in behaviour.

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
| run | `internal/cli` | `App`, one run of the command line: its writers, the crew file, the state lock, the ledger, transports, metering, exit codes, registration, the seams tests replace | domain, base |
| domain | `internal/<subject>` (exists) | the logic, one package per subject, facts taken as arguments where it can | domain below it, base |
| base | `internal/txt`, `fsx`, `tmux`, `events`, ... | small shared tools | base |
| texts | `internal/docs` | the embedded `zmina skill` sections and the role texts (planner, dev, reviewer) | nothing |

Rules, each one checked by `internal/cli/layers_test.go`:

1. An area never imports another area. What two areas share goes down: into `internal/cli` when it is about the run
   (the crew, the lock, the ledger, how a command prints), into a domain package when it is logic.
2. `internal/cli` imports no area.
3. No domain or base package imports `internal/cli` or an area.
4. `cmd` holds no logic: the root command, the version and the list of areas.

## The areas

| Area | Commands | Today's files |
|---|---|---|
| `task` | task, tasks, criteria, claims, acceptance, handoff | task, tasks, claims, criteria, acceptance, handoff, reached, check, duties, owner, autonomy |
| `review` | review | review |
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
An area past about 5k lines splits further when it moves (`mesh` into `org` and `move`, `crew` into `crew` and
`seat`).

## What has to move first

442 declarations in `cmd` are used from an area other than their own. Each one gets a home before its area can move:

- about the run (loading the crew, the state lock, the ledger, a printed footer, a transport): `internal/cli`;
- logic (a parser, a rule, a ranking, a store): the domain package of its subject, new or existing;
- used by one other area only, and belongs there: that area.

`internal/cli` must stay small: it is what every area reads. Logic that lands there by default is the tangle again.

## The steps

Each step is one pull request, `make verify` green, no change in what any command does or prints.

1. Texts: `cmd/skill_*.md`, `planner.md`, `dev.md`, `reviewer.md` move to `internal/docs`, embedded there.
2. Run layer: `app` becomes `cli.App` with exported fields and methods; the shared helpers it needs move with it;
   `register` moves to `internal/cli`, so an area registers its own commands. The areas stay in `cmd` for now, as a
   type that embeds `*cli.App`.
3. The leaf areas, those no other area calls once step 2 is in: `sim`, `review`, `learn`, `lean`, `doctor`, `spend`,
   `rules`.
4. The rest, one area at a time, each one's shared declarations moved down first: `asks`, `task`, `work`, `shift`,
   `runtime`, `crew`, `mesh`, `ui`.
5. `cmd` keeps the root; `layers_test.go` turns on for every rule.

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
