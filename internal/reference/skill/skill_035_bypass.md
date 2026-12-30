## Permission prompts: one switch

`bypass: on` or `off` in the crew file, or under `nodes.<node>`, says whether the roles run without permission prompts. Absent, zmina adds nothing
and each role starts as its own `args` and keys say.

```
zmina bypass            # what holds here, why, and which roles still run in another mode (--json)
zmina bypass off        # every role on this machine asks for permission from now on
zmina bypass on         # they stop asking
zmina bypass --clear    # forget this machine's choice, go by the crew file
```

`zmina init` writes `bypass: on`. The cockpit's Settings have the same switch for every crew of this machine (without `--now`).

Only the owner switches it; a role is refused. The choice is this machine's (`bypass.json` beside the crew's state): it never travels with the
crew file. The log has `bypass` with who and what.

**What wins**, first to last: `off` on this machine; the role's own mode when it names one (`--permission-mode` or
`--dangerously-skip-permissions` in `args`; `approval_policy`, `sandbox`, `mode` or a Codex `profile`); `on` on this machine; `nodes.<node>.bypass`; the
crew's `bypass`. So `off` on the machine reaches a role whose `args` ask for bypass, and `on` leaves a role on `dontAsk` or `plan` as it is. `bypass: off` in the crew
file is a default like `on`: it does not reach a role that names a mode.

| | `on` | `off` |
|---|---|---|
| Claude | `--permission-mode bypassPermissions` | `--permission-mode default` in place of that and of `--dangerously-skip-permissions`, and `disableBypassPermissionsMode` in zmina's `--settings`, so the user's or a project's settings cannot turn it on either |
| Codex | `approval_policy: never`, `sandbox: danger-full-access` | `on-request`, `workspace-write` |
| Antigravity | `approval_policy: never` | `on-request`, `workspace-write` |

`off` never loosens: a `read-only` sandbox and an `untrusted` policy stay. A role that names a mode other than bypass is not touched. Hooks, a kit's deny rules, limits
and budgets hold in both.

**Roles that are up** take the new mode by a restart on the conversation they are on: an idle one at once, a busy one when its turn ends (the beat does it, also after
a crash of the command). A role with a draft in its input line or a dialog on its screen waits until that is gone. `--now` cuts the turn instead, drops a draft and closes a dialog;
the role is told that its turn was cut. Until it has restarted, a role gets no queued work (the owner's own line goes through), and `zmina ls` and `zmina bypass` name it. An edit of
`bypass:` in the crew file restarts nothing: it holds from each role's next start.

`zmina doctor` warns when the machine's managed settings forbid bypass (`disableBypassPermissionsMode`), when the crew runs as root, where claude
refuses it, and when `bypass.json` does not read (the roles then start as with `off`).
