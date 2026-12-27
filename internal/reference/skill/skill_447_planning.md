### Comparing overnight plans

Check whether the requested result already exists before opening work. Use `zmina plan skip "request" [--project name] [--url ref] [--json]` to look for an existing delivery or open duplicate with the same project and text or URL. With no request or URL, `zmina plan skip --older 30d` also finds parked items overdue for review. It reports unreadable records. Never close or drop work on a match alone. Confirm scope, current evidence and the owner's intent first.

For a deadline, write one goal with acceptance checks, role capacity and ordered steps. Use `examples/overnight.json` as a starting point. Each step offers one or more methods. Estimate whole minutes, cost in cents, peak risk on a 1–5 scale and whether the effect can be reversed. Describe the evidence each method would supply for a named acceptance check. Name prerequisite steps under `after`.

```sh
zmina plan compare examples/overnight.json --from 2026-01-01T03:00:00Z --deadline 2026-01-01T08:00:00Z --reserve 30m --json
```

By default `--from` is now and the delivery reserve is 30 minutes. Use explicit offsets. The comparison enumerates up to 256 combinations, one method per step, and schedules each backward from the deadline less reserve. An available seat runs one step at a time. Use capacity available to this goal after other commitments. The scheduler uses a deterministic reverse dependency order with file order as the tie break. It does not search every possible ordering. A negative margin or missing evidence makes that schedule infeasible. A candidate has no compatible schedule that improves at least one of cost, peak risk, irreversible count or margin without worsening another. Costs and risks come from the brief. The command creates no tasks and promises no delivery. Get actual acceptance evidence when the work runs.
