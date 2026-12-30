# zmina examples

A crew to read and to start from: five roles and the boot documents that make them work together
through zmina's task ledger. Nothing here is a live crew; copy it and change it.

| File | What it shows |
|---|---|
| `crew.yaml` | a named crew (own tmux server and ticker), per-role model and flags, a scheduled role, a temporary seat |
| `agents/dispatcher/AGENT.md` | the session that never sleeps: routing, recording tasks, health notes from the ticker |
| `agents/dev/AGENT.md` | a developer seat: works in the task's worktree, closes its own task |
| `agents/designer/AGENT.md` | a judgment seat: answers as a decision, asks the owner only with a proposed answer |
| `agents/reviewer/AGENT.md` | a read-only seat that reviews another task's worktree |
| `agents/scribe/AGENT.md` | a scheduled seat: the ticker starts it and types its prompt; it closes its run's task |
| `plugins/zmina-plugin-log` | the smallest plugin: appends each event zmina tells it to a file (`zmina skill plugins`) |
| `plugins/zmina-plugin-dir` | a source: a folder of JSON files as a tracker that several crews take work from and report to (Python 3) |

## Try it

```
mkdir -p ~/.zmina/example && cp -R examples/. ~/.zmina/example/
$EDITOR ~/.zmina/example/crew.yaml          # namespace, dir, models
(cd ~/.zmina/example && git init && git add crew.yaml agents && git commit -m "Add the crew")
zmina --config example ls
zmina --config example up dispatcher
zmina --config example ticker install       # its own ticker (launchd on macOS, systemd on Linux)
```

A crew starts only from a crew file committed in git: commit again after each edit by hand (`zmina seat` commits its own).

Then talk to `ex-dispatcher` from a terminal (`zmina --config example attach dispatcher`) or from
claude.ai/code. Take it down with `zmina --config example down --shift` (`--all` leaves the dispatcher up) and
`zmina --config example ticker uninstall`.

## How the pieces meet

```
owner ──▶ ex-dispatcher ── zmina task new dev --repo api --worktree "…" ──▶ T-7 + worktree
                │
                └─ SendMessage(ex-dev, "T-7 · worktree … · done when …")
                                   │
ex-dev ── works in the worktree ── zmina task done T-7 --note "…" ──▶ ledger
   │
   └─ SendMessage(ex-dispatcher, "T-7 done: …") ──▶ dispatcher relays to the owner

ticker (every minute) ── health notes, scheduled runs, queued lines ──▶ ex-dispatcher / roles
```

Every boot document follows one shape — role, boot checklist, how a task is worked, boundaries —
and points at `zmina skill` for the commands instead of repeating them.
