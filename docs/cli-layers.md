# Where a command lives

Start with the command's area under `internal/cli/`. It owns the arguments, output,
execution and private helpers. [The root](../cmd/root.go) assembles the areas into
one Cobra tree for each invocation.

```mermaid
flowchart TD
    root["cmd · compose a fresh root"]
    area["Command area · tasking, working, …"]
    ops["Shared operation · assign, delivery, …"]
    run["internal/cli · run state and registry"]
    domain["Domain packages · shift, ledger, route, …"]
    root --> area
    root --> run
    area --> ops
    area --> run
    area --> domain
    ops --> run
    ops --> domain
    run --> domain
```

Arrows show allowed imports. Areas cannot import each other. Each shared operation
has at least two production areas as clients and cannot import another operation.
Domain packages cannot import the command line. The entry point also uses
`internal/crewname` to resolve a crew name before dispatch.

## Find the owner

| If you are changing | Start in |
| --- | --- |
| Tasks, handoffs, acceptance and review | [tasking](../internal/cli/tasking) |
| Work, plans, worktrees, merge loop and follow-up checks | [working](../internal/cli/working) |
| Rules, criteria and routing | [ruling](../internal/cli/ruling) |
| Owner decisions, to-do items and parked work | [asking](../internal/cli/asking) |
| Crew files, roles, seats and crew history | [crewing](../internal/cli/crewing) |
| Starting roles, attaching, ticking and retiring | [shifting](../internal/cli/shifting) |
| Peers, organizations, remote commands and moves | [meshing](../internal/cli/meshing) |
| Local messages, acknowledgments and reminders | [messaging](../internal/cli/messaging) |
| Runtime hooks, transcripts, inbox and plugins | [running](../internal/cli/running) |
| Web UI, sign-in, chat and terminals | [cockpit](../internal/cli/cockpit) |
| Usage, limits, budgets and reports | [spending](../internal/cli/spending) |
| Lessons, retrospectives and memory | [learning](../internal/cli/learning) |
| File reads, search, maps and the embedded reference | [reading](../internal/cli/reading) |
| Item details and crew documents | [showing](../internal/cli/showing) |
| Doctor, recovery, kit and demo | [checkup](../internal/cli/checkup) |
| Simulation and fault scenarios | [simulate](../internal/cli/simulate) |

## Add a command

Register a factory beside the command. Each factory creates fresh flags and binds
its handlers to the run. [The task command](../internal/cli/tasking/tasks.go)
registers its help group this way.

```go
func init() {
    commands.Add(cli.GroupDispatcher, build((*area).taskCommand))
}
```

A command can appear under a parent owned by a different area. For example,
[working](../internal/cli/working/area.go) registers `task after-merge` with
`commands.AddUnder("task", build((*area).taskAfterMergeCommand))`.
The registry connects parent and child when the root is built.

Add a new area to [cmd/areas.go](../cmd/areas.go) once. Use `AddCheck` for doctor
checks, `AddServices` for node handlers and `AddCompose` for shift setup.
Register scheduled work with `AddBeat` and put its name in
[cmd/beat.go](../cmd/beat.go). The order matters.

## Share a behavior

1. **One area calls it.** Keep it private in that area. An integration test
   using a helper does not make the helper shared production code.
2. **It can run without the CLI.** Put it in the package that owns the facts.
   For example, `internal/taskproof` verifies task evidence and `internal/sweep`
   reads and writes retry markers.
3. **Several areas need the same command operation.** Give the operation a
   package under [internal/cli/ops](../internal/cli/ops). Pass the writer,
   crew or locked shift it needs. For example, `assign.PickRole` takes the
   error writer and shift. The caller owns the transaction.
4. **It belongs to every run.** The [run layer](../internal/cli) owns the
   registry, writers, crew selection, identity, state transactions and exit
   handling. `App.Copy()` gives a nested command its own writers and beat
   order. `App.WithState` holds the lock while the callback runs and saves
   the result. Code called inside that callback uses the existing shift.

When two areas need to cooperate at runtime, bind the callback in
[cmd/root.go](../cmd/root.go). For example, a remote task wait calls `SyncNode`
after releasing the state lock. The mesh area supplies the implementation.

## Verify the change

| Contract | Check |
| --- | --- |
| Allowed imports and shared operation clients | [TestLayers](../internal/cli/layers_test.go) scans every Go file, including platform and slow files. |
| Run helper ownership | [TestRunHelpersHaveMultipleConsumers](../internal/cli/run_surface_slow_test.go) uses Go types to find exported functions and `App` methods used by only one client. `Beat` and `Check` dispatch callbacks registered by multiple areas. |
| Fresh roots, aliases, checks and scheduled work | [Registry tests](../internal/cli/registry_test.go) and [composition tests](../cmd/areas_test.go) exercise both local and assembled trees. |
| Command paths, aliases, help groups and flags | [TestCommandInventory](../cmd/inventory_test.go) compares a fresh root with [commands.txt](../cmd/testdata/commands.txt). Update it only for an intentional CLI change. |
| Owner approval | Move protected logic together with its [path rule](../internal/rule/accept.go), [test](../internal/rule/protected_paths_test.go) and [reference](../internal/reference/skill/skill_220_todo.md). Keep unrelated files outside that rule. |

Use `clitest.Run` for an area's own commands. For cross-area tests use an external
test package and `clitest.UseTree(cmd.NewRoot, cmd.Wire)`. The sandbox and fixtures
live in [clitest](../internal/cli/clitest).

```sh
go test ./internal/cli ./internal/rule ./cmd -run 'Test(Layers|Protected|OwnerChecks|CommandInventory|EveryBeat|TickRunsRetention)'
go test -tags slow ./internal/cli -run TestRunHelpersHaveMultipleConsumers
make verify
make test
```
