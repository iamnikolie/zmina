# zmina

Go + Cobra. See [the CLI guide](docs/cli-layers.md) for the area map, examples and import checks.
- `internal/cli/<area>` owns a command and its private helpers. Register a factory beside it with
  `commands.Add(cli.GroupSetup, build((*area).fooCommand))` or `AddUnder` for a child. Areas never import one another.
- `internal/cli/ops/<operation>` holds an operation used by at least two command areas. It can import the run and
  domain packages. It cannot import another operation, an area or `cmd`. Pass only the inputs the operation needs.
- `internal/cli` owns the run, state transactions, identity and registry. Copy a run with `App.Copy()` when
  redirecting output. Keep helpers used by only one area in that area.
- `cmd/` builds the tree, binds callbacks, orders the beat and owns aliases, help groups and version. Register
  an area in `cmd/areas.go`, scheduled work via `AddBeat` and `cmd/beat.go`, doctor checks via `AddCheck`,
  shift setup via `AddCompose` and node handlers via `AddServices`.
`NewRoot(out, err)` builds the whole tree per run, every command with its own flags (no package-level flag
variables). `internal/reference/skill/skill_*.md` (one file a section) and `internal/reference/roles/*.md` are
embedded and are the spec. `cmd/testdata/commands.txt` is every command and flag: a move leaves it as it is.

Everything else lives in `internal/*`, one package per subject, each saying what it is in its package comment. The map,
always current: `go list -f '{{.ImportPath}}: {{.Doc}}' ./internal/... | sed 's#.*/internal/##'`. A new package
gets such a comment; nothing here lists packages by hand.

Where code goes:
- Logic that can run independently of the CLI belongs in its domain package under `internal/`.
- Some packages take their facts as arguments and stay that way: no crew file, no shift state, no clock of their own
  (`rule`, `route`, `work`, `flow`, `screenrules`, `cron`; `org` reads only its own declaration). What they need
  from the crew, the ledger or git lives in a sibling: `rulework`, `workops`, `orgops`.
- `internal/shift` is the beat (roles, tick, queues, state, tested with fakes); code `shift` imports cannot import it.
- Small text helpers are in `internal/txt` (Plural, Clip, Age, Short12, IfEmpty, ...): use them, do not copy them.
- A move of code between packages (many files, names changed) lands only while no other zmina task branch is open:
  check `git worktree list` first, and say in the task that others wait for it.
- Test helpers: `internal/testgit` for git in tests, `internal/testtmux` for tmux; `internal/cli/clitest` for the rest:
  the sandbox TestMain every package of commands runs, `Run` for one area's commands, and the whole-tree fixtures
  (zm, crews, roles up in fakes) over the tree a TestMain hands it (`clitest.UseTree(cmd.NewRoot, cmd.Wire)`);
  `internal/shift/fixture_test.go` for the beat's. An area's own tests are `package <area>`; one that runs other
  areas' commands too is `package <area>_test` and reaches the area's internals through its `export_test.go`.

- `make verify-changed BASE=<reviewed head>` is a fix round's one run at its final commit: the touched packages when the fix is small, else `make verify`.
- `make test` (with the slow tests), `make test-slow`, `make install`; `golangci-lint run` is clean (config in `.golangci.yml`, which reads the `slow` tag). go.mod follows the current stable Go (`go 1.27.0`, `toolchain go1.27.5`): bump both when a stable or patch release ships; CI and release builds read them from go.mod. Dependencies stay on their latest stable line (goldmark stays on v1 while its v2 calls itself early).
- The fast gate (`make verify` -> `make test-fast`) must give the same answer on a loaded machine. A test that runs a real program outside the repo (the Codex CLI, `go`, a second zmina), ends process groups, or waits on real time a loaded machine can stretch, goes behind the build tag `slow` (`//go:build slow`, a file of its own; `make test` and `make test-slow` run it, test-fast leaves it out). Where a fake clock or a poll fixes the wait, fix the test instead of tagging it.
- Any change to commands or the crew file updates the agent reference in the same commit: `internal/reference/skill/skill_<order>_<topic>.md`, one file a section (`skill_000_intro.md` first; joined in their names' order and embedded). A new section is a new file numbered between its neighbours.
- Files the live crews have written must stay readable: `state.json` (versioned; decodeV1 reads the first format),
  `tasks/*.json`, `crew.yaml`. A new field is optional; a renamed value keeps its old name readable. A field added
  to or removed from `state.json` moves `stateVersion` (an older build refuses a higher number, and so never
  saves the state back without a field it does not know); `TestStateFieldsGolden` fails until it has, and
  `go test ./internal/shift -run TestStateFieldsGolden -update` records the new set.
- tmux targets are `=name` / `=name:`; in zsh quote them (`=word` is command-path expansion).
- The repo is public: fixtures, examples and docs use neutral names (alex, acme, T-1). Never a real person, client,
  ticket id, host or path from a live crew. A commit message carries no AI attribution line (an assistant as
  Co-Authored-By, "Generated with ...", a session-link trailer): `make public-check` fails on it.

Before you close a task, go through the change once more with these questions; they are where most review rejects
come from. Say in the result's summary which of them the change touches and how it answers them.
- Each new write that persists: what if the process dies right after it, or the next step fails? Is a retry
  harmless? Mark a step done only after its effect is committed.
- Each read-modify-write of a file another process writes: which lock covers it, and is the file re-read under it?
  An atomic rename is not a lock.
- The state or rule you changed: find every caller and entry point (the other runtime, another command, an early
  return). Does the new rule hold on each, not only the one path the task named?
- Every identity or dedupe key survives an edit, a reorder, a reopen, retention and a late event: never display
  text, a list position, a field that changes, or a timestamp.
- Path checks resolve links at each step and compare without case on macOS; an action only the owner may take
  checks `ownerHand()`, never `actor()`.
- Which records this change writes must be cleared when the task is reopened?
- Each behaviour the change adds or fixes has a test that fails without it.
