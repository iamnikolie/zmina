### Acceptance

To check a local delivery independently, enroll an open work **before** the change. The owner selects a
dedicated, sanitized subdirectory of the crew's working directory. Stage only material the reviewer may see.
All automatic delivery requirements still apply. An explicit `work done` records a manual close without
claiming independent confirmation.

1. Prepare the old version in `release/` and write the plan below. Set a future due time. For a known earlier
   request add `requested_at` in RFC 3339, at or before work creation. The reviewer is a crew role distinct
   from the authors or `hand` for the owner.
2. Run `zmina acceptance plan W-1 --file plan.json`. This saves the original title, why, done check,
   delivery mode, file hashes, indicator values and observed checks. An empty staging directory works
   for a new product without guardrails or journeys. Only an explicit `--replace` changes the approved
   baseline and clears the active review.
3. Stage the new version. A completed author must name `release/index.html` on its own line in the
   handoff's `artifacts` field. `zmina acceptance verify W-1` reads that local file and reports its size,
   SHA-256, author task and result revision. For a work without a plan, supply
   `--artifact release/index.html`. If a delivery pinned a revision, a later result cannot replace it.
4. `zmina acceptance scope W-1` compares the brief and all files in the staged tree. Exact paths or directories
   in `areas` are allowed. A new, changed or removed file outside them or a changed brief requires review.
   Files outside this tree are outside the comparison. `zmina acceptance run W-1` repeats the approved checks
   and saves failures as well as successes. `zmina acceptance show W-1` pairs observations and lists changes.
   A failed check blocks automatic delivery. Starting a new run first retires the previous verdict.
   A failed probe or interruption leaves an `incomplete_trial` and keeps the prior observations in history.
   Retry the run and request a fresh review.

```json
{
  "root":"release", "artifact":"index.html", "reviewer":"auditor",
  "areas":["index.html","latency.json"],
  "criteria":[{"id":"buy","requirement":"A reader can buy the release","file":"index.html","contains":"Buy now"}],
  "guardrails":[{"id":"latency","file":"latency.json","field":"ms","better":"lower","max_worse":5}],
  "goal":{"metric":"orders","unit":"copies","owner":"alex","baseline":4,"target":12,"due":"2031-02-01T10:00:00Z"}
}
```

The optional latency rule reads a numeric field from both versions of `latency.json`, for example
`{"ms":40}`. A rise over 5 fails this rule. Use `higher` for values that should increase. Each criterion
has a unique ID and a case-sensitive text check. The stage must contain regular files and directories only,
at most 256 entries and 8 MiB total. Hidden paths, symbolic links, absolute paths and external URLs are refused.

#### Visitor journeys

For a black-box check, add `journeys` to the plan, for example

```json
[{"id":"purchase","steps":[{"path":"/start","status":200,"contains":"cart created"},
  {"path":"/cart","status":200,"contains":"Buy now"}]}]
```

Provide an isolated, disposable HTTP fixture using synthetic accounts. Add `--origin http://127.0.0.1:8080`
to **both** plan and run. The server must serve the current artifact at its relative path, here
`/index.html`. Its bytes must match. Only these owner commands issue HTTP GETs. Each journey starts with
fresh cookies and shares them across its steps. No redirects, proxies, other hosts or ambient credentials.
At most 24 visits, 3 seconds each, 20 seconds total. Zmina retains status, hashes, sizes and match results.
The operator starts and resets the fixture. The work beat never runs supplied code or contacts a server.

#### Independent review and follow-up

`zmina acceptance packet W-1` prints a private temporary directory with the approved brief, criteria,
journeys, file hashes and a non-executable copy of the exact staged files. Give only that directory to
a fresh reviewer. Zmina sends nothing. Remove the directory after use. This limits the context supplied
by the packet. It does not sandbox a reviewer or inspect staged content for private information.

The designated reviewer checks the **original intent** and records one observation and explicit pass
or failure per criterion. Submit `zmina acceptance review W-1 --file review.json`, using the actual
run ID from the packet. For example, `{"run":"RUN_ID","criteria":{"buy":{"pass":true,"observation":"Fresh guest sees Buy now and reaches checkout."}}}`.
The reviewer must be independent of both the current assignment and the original role and writer
of each pinned author result. This includes copies, renamed roles and the owner's hand. Reassigning
a completed task cannot make its author eligible. A later revision, changed staged bytes or a reopened
work invalidates the approval. The beat rechecks the bounded local stage immediately before saving
the automatic closure. A parent waits for a planned child's recorded closure. The original delivery
record stays pinned.

`zmina acceptance report` shows each work's request time, its source, closure and independent confirmation.
It uses creation when no earlier request was supplied. The duration ends at confirmed delivery. Missing
confirmation stays empty. An optional goal schedules a local owner check seven days after confirmation
and another for the target date. `zmina acceptance report --due` lists outstanding measurements.

Use `zmina acceptance measure W-1 --file reading.json` with an observed reading, for example
`{"metric":"orders","unit":"copies","value":13,"source":"shop report","observed_at":"2031-02-02T10:00:00Z"}`.
The owner supplies a source and an actual timestamp between delivery and now. Zmina checks the metric and
unit, computes change and target attainment, and settles checks covered by the reading. Dismissing a
reminder supplies no measurement. A goal with a lower target is met when its value falls to or below it.
