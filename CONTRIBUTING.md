# Contributing

Thanks for taking a look. This is a small, focused CLI — bug reports and pull
requests are welcome, and so is a plain question in an issue.

## Reporting a bug

Include the output of `zmina version`, `zmina doctor`, your OS, `tmux -V` and
`claude --version`, the exact command you ran, and what you expected instead.
**Redact anything private** — paths, prompts, screens — before pasting.

## Pull requests

Before opening one:

```bash
make fmt           # gofmt -w .
make vet           # go vet -tags slow ./...
make test          # publiccheck, gofmt check, go test -tags slow -race -count=1 ./... (needs tmux 3.2+ on PATH), as CI
make test-fast     # go test ./..., cached, without the race detector and the slow tests, while working
make test-slow     # only the slow tests (below), nothing cached
make verify        # publiccheck, gofmt check, vet, lint, test-fast: the gate a task closes on
golangci-lint run  # config in .golangci.yml
```

`make test`, `make test-fast`, `make test-slow` and `make verify` run their `go test` step one at a
time on the machine, in order of arrival, whatever worktree they start in (and
with a crew's done check that sets `turn: true`), so several suites started
together do not slow each other's timing tests into the red (`tools/testturn`, a
flock on `/tmp/zmina-test-turn.<n>` the kernel drops when the run ends or dies).
A run that waits says who holds the turn and for how long, and after
`ZMINA_TEST_WAIT` (default `30m`) gives up with exit 75: it could not run, no
test failed (make itself then exits 2 with `Error 75`). `ZMINA_TEST_SLOTS`
(default 1) lets a bigger machine run more at once; a caller that already holds
the turn passes it down in `ZMINA_TEST_TURN`, so the tests inside it do not wait
for it; where `CI` is set there is no turn. A bare `go test ./...` takes no
turn.

`make install` also builds the turn as `zmina-testturn` and links it into `~/.local/bin` beside `zmina`, for a script outside
this repository that runs a heavy test command in a repository whose `go.mod` has no `tool` line for it: `zmina-testturn go
test ./...` takes the same turn, with the same environment.

The slow tests are the ones under the build tag `slow` (`//go:build slow`): they run a
real program outside this repository (the Codex CLI, `go`, a second zmina), end process
groups or wait on real time, so a loaded machine moves what they wait for. `make test-fast`
and `make verify` leave them out so that gate gives the same answer on a busy machine;
`make test` and CI run them. A new test of that kind goes behind the tag, in a file of its
own (`go test -tags slow ./pkg` runs it by hand).

CI runs the tests on Linux and macOS, and once on Linux golangci-lint, a `go mod tidy`
diff and `tools/publiccheck` (its always-on rules: no addresses outside loopback and
documentation ranges, no home paths, no AI attribution line in a commit message), so a green local run usually means a green PR.
A release tag runs the same checks again before anything is built.

House rules:

- **One concern per PR.** A bug fix and a refactor in the same diff take three
  times as long to review.
- **A test for every behaviour change.** `internal/shift` is tested with fakes;
  `internal/tmux` and the command areas against a real tmux server.
- **A command lives in its area.** Keep private helpers in the same package.
  Shared operations live in `internal/cli/ops/<operation>`. The
  [CLI guide](docs/cli-layers.md) maps commands to areas and explains the
  tests that enforce the import rules and check who uses each helper.
- **Files a running crew wrote stay readable.** `state.json`, `tasks/*.json`
  and `crew.yaml`: a new field is optional, a renamed value keeps its old name
  readable.
- **Hook command lines are an API.** A running role keeps the command lines
  zmina wrote into its start (`pending --brief`, `_turn-end`,
  `_permission-request`, `_stop-failure`, `_read-guard`, `_limits-tap`, the
  `_codex` flags) and runs them with every zmina installed after it. A
  rename keeps the old name as an alias for at least two minor releases.
  Every line a release wrote is frozen in `cmd/testdata/hook-lines.txt`
  (append only); `TestHookCommandsResolve` fails when a name or flag one of
  them uses is gone, and when a new line or flag is not appended there.
- **Update the docs in the same commit.** Any change to the commands or the
  crew file must also update the reference, `internal/reference/skill/skill_*.md` (one file a section, embedded in the binary, printed by
  `zmina skill`, and the single source of truth for command UX) and, where it
  shows, `README.md`. A test fails when a command or flag is missing from it
  (`cmd/skill_coverage_test.go`; a deliberate gap goes in `cmd/skill_exempt.txt`
  with its reason).
- **Conventional commit subjects** — `feat:`, `fix:`, `docs:`, `refactor:`,
  `test:`, `chore:`. Release notes are generated from them.

## Releases

Maintainer-only. Tag and push:

```bash
git tag -a v1.2.3 -m "v1.2.3"
git push origin v1.2.3
```

GoReleaser builds archives for linux/darwin on amd64 and arm64, publishes the
GitHub release with a generated changelog and updates the Homebrew formula.
