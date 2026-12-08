# zmina

Go + cobra. `cmd/`: one file per command group; `NewRoot(out, err)` builds the whole tree per run, every command
with its own flags (no package-level flag variables); `skill.md` is embedded and is the spec. `internal/crew` (crew
file: parse, resolve paths, check; `edit.go` edits it as a YAML tree for `zmina seat`; `history.go` keeps its versions in `crew.d/history`; `layout.go` names every
file of a crew), `internal/shift` (roles, tick, schedules, queues, state — tested with fakes), `internal/ledger`
(task + worktree rules), `internal/task` (`tasks/T-<n>.json`), `internal/work` (works, the owner's outcomes: `works/W-<n>.json`, their status worked out from their steps (tasks that name them) and parts, no model; no crew file, no clock), `internal/worktree` (git), `internal/tmux` (the
role's tagged pane; tested against a real tmux), `internal/registry` (Claude Code `<ns>/sessions/<pid>.json`),
`internal/screenrules` (what zmina reads on a role's screen as embedded rows, one table per engine, with a small matcher and the crew's optional `screen-rules.yaml` over them; no crew, no state), `internal/events` (`events.jsonl`), `internal/host` (what the machine says: memory short, MemAvailable and PSI on Linux, the pressure level on macOS; when it last woke; no crew, no state), `internal/limits` (plan limits: the status-line tap's file for Claude, Codex rollouts, staleness, policy; no crew, no state), `internal/route` (the crew file's routing rules as a pure function: rules, seat state and limits in, a seat and why out; no crew file, no state, no clock), `internal/rule` (decisions by rules as pure functions: the facts zmina gathered in,
a verdict out, only yes or owner, every fact kept with what it wanted and got; no crew file, no task, no state, no clock), `internal/org` (organizations: the owner-signed declaration `orgs/<org>/org.json`, its rev, and the admission rule between member crews; no crew file, no node, no clock), `internal/space` (an organization's shared space on one machine: the publish operation and its journal, path rules, the secret scan, the budget; no crew file, no node, no network), `internal/cron` (five-field schedules, no dependency), `internal/watch`, `internal/plugin` (plugins: the events a program is told of on its stdin, its lookup and run under a deadline, what each was told, the plan of what to send; no crew state, no clock), `internal/mesh` (nodes:
keys signed by the owner's key, signed envelopes, the stdio protocol peers speak over ssh; tested over pipes).

- `make verify-changed BASE=<reviewed head>` is a fix round's one run at its final commit: the touched packages when the fix is small, else `make verify`.
- `make test`, `make install`; `golangci-lint run` is clean (config in `.golangci.yml`). go.mod follows the current stable Go (`go 1.27.0`, `toolchain go1.27.4`): bump both when a stable or patch release ships; CI and release builds read them from go.mod. Dependencies stay on their latest stable line (goldmark stays on v1 while its v2 calls itself early).
- Any change to commands or the crew file updates `cmd/skill.md` in the same commit.
- Files the live crews have written must stay readable: `state.json` (versioned; decodeV1 reads the first format),
  `tasks/*.json`, `crew.yaml`. A new field is optional; a renamed value keeps its old name readable. A field added
  to or removed from `state.json` moves `stateVersion` (an older build refuses a higher number, and so never
  saves the state back without a field it does not know); `TestStateFieldsGolden` fails until it has, and
  `go test ./internal/shift -run TestStateFieldsGolden -update` records the new set.
- tmux targets are `=name` / `=name:`; in zsh quote them (`=word` is command-path expansion).
- The repo is public: fixtures, examples and docs use neutral names (alex, acme, T-1). Never a real person, client,
  ticket id, host or path from a live crew.
