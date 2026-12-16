## Memory pass — zmina tidies the roles' auto memory

Claude Code's auto memory is a folder per project in the namespace (`<namespace>/projects/<dir>/memory`): `MEMORY.md`,
an index every session of every role loads whole into every request, and the memory files it links, read when a
session needs one. Left alone the index grows by a line a memory and is paid on every turn (Fresh start size). zmina's
memory pass is part of zmina, not a role: a model that tidies the memory of the crew's directories (the crew's `dir`
and each Claude role's) once an index is past `max`.

| Command | Does |
|---|---|
| `zmina memory ls` | the pass's settings, each memory directory of the crew on this machine with its index size, files and last pass, then the runs (id, directory, cost, what it did, `reverted`) |
| `zmina memory tidy [--dir <memory dir>] [--mode auto\|inline\|read] [--dry-run]` | run now, by hand or by any role (the dispatcher's way to ask for it): every memory directory of the crew, or the one named, whatever its size; `--mode` for this run (below); `--dry-run` asks the model and prints its plan, changes nothing |
| `zmina memory show <run>` | one run: its summary, the files written, each file dropped and why, where its archive is |
| `zmina memory revert <run>` | put the directory back as it was before the run; what is there now is archived first (`reverted/` beside `before/`) |

The crew file: `memory: off`, or a block — `every` (how long a directory waits after a pass, `7d`, `72h`, a day at
least; default 7d), `max` (the index size in tokens past which the ticker runs the pass, 1k to 50k; default 3k),
`model` (default opus), `budget` (dollars a run, default 8, at most 50), `mode` (how the model gets the files: `inline`, all of
them in its first request, one call and quicker; `read`, it reads them one by one with its tools; `auto`, the default,
inline while the index and files hold at most 650k characters, about 250k tokens), `enabled: false`. On by default: it runs only where an
index is past `max`.

The run: the ticker starts `zmina memory tidy --scheduled` as a process of its own (output in
`<state>/memory/run.log`) when a directory is due and the Claude plan is not held; one pass a crew at a time. For each
directory, one read-only `claude -p` under the crew's namespace (the lessons' seat: Read, Grep and Glob confined to the
memory directory, no settings file, no MCP, `--max-budget-usd`, its answer held to a JSON schema) reads the index and
every memory file and answers with a plan: the whole new index (a line a memory, no content), the files it writes
whole (rewritten shorter, or merged), the files it drops, each with why (stale, superseded, duplicate, empty, a log of
one task). The brief keeps the owner's corrections and preferences, rules and pitfalls still true, and volatile facts
only as a pointer to where to check them. zmina checks the plan (plain `.md` names in the directory, a drop of a file
that is there and is not also written, every link of the index to a file that will be there, every file that stays
linked, at least a fifth of the files kept once there are 10 or more) and applies it: the directory is copied to
`<state>/memory/runs/<id>/before/` first, each file written to a temporary name and renamed; a file the plan writes or
drops that a role changed while the model worked is left as it is, and one that appeared is kept with its index line.
The run is recorded in `runs/<id>/run.json`; the owner's todo gets a look, nothing to answer: `memory tidied: 157 → 61
files, index 9k → 2k tokens`, the directory, the summary, and the show and revert commands. Events `memory-tidied` and
`memory-failed` (each with the cost) and `memory-reverted`. The model has 50 min for a directory; a failed run (no answer, or a plan zmina refused) is tried again a day later.

