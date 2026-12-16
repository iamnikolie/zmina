### Weekly retrospective and lesson sharing

Run `zmina learn retro [--week 2026-01-05] [--weeks 4] [--org acme] [--json]` as owner. The last week is the
latest completed UTC week unless you name an earlier Monday. Choose 1 to 16 weeks. The default scope is the selected
crew. An explicit organization includes its declared member locations, with a fresh read from each paired peer.
A missing member or damaged record makes the report partial. Totals cover responding members only. No model runs,
no message goes to a seat and no task or instruction changes.

The report separates weekly task closures, finished top-level works and recorded agreement acceptances. It lists
finished work IDs in the window, open commitments and owner decisions **now**. It uses the same event definitions
and skips the first partial log day for counts as `learn counts` does, with UTC boundaries here. It shows covered
crew-days and samples from each member. Retained ledger rows reflect current edits and reopenings. Historical
totals can therefore change between runs. The following observations are leads for review.

- **Briefs.** Two or more placeholder requests, placeholder criteria, tasks lacking recorded acceptance criteria or
  checks, or works lacking a done condition. A linked work may supply the criterion. A missing or remote work makes
  the omission uncertain. Compare each task group with the other tasks created in the window. Rework counts
  distinct tasks with a reopen from done, a failed merge gate or post-merge check, or a review rejection that
  verification did not overturn. The comparison cannot establish why a task needed rework.
- **Policies.** Two or more explicit budget refusals, rejected lesson filings or relapses of the same lesson for the
  same role. Count once per task, or once per UTC day for observations without task IDs. A relapse identifies the
  repeated lesson. These events cannot establish intent or detect violations of arbitrary prose.
- **Automation.** At least three matching requests over two or more days, with the same role, project, repository,
  criteria and passing check command. A bypass, unsettled review, known rework, failed or incomplete matching run
  or insufficient retained coverage disqualifies the group. Inspect the example tasks before scripting anything.
- **Debt.** Track open lists of deferred review findings and newly parked findings each week, plus outstanding
  owner decisions past their deadline or seven days old when no deadline exists. Explicit decisions and
  security questions count even without a recommendation. A closed item's last ledger
  update estimates its closure. Current lists show findings and link to rework and owner decisions in the window
  by exact task ID. A link does not establish that the finding caused the escalation. Parked personal notes,
  look-only items and questions addressed to another seat are excluded.

The local process groups ledger fields in memory. The retrospective sends counts, role names, IDs, dates, fixed
labels and guidance. Task text, check commands, findings, answers and transcripts stay out of its output. The peer
form `learn retro --probe <request>` reads one crew only. Peer evidence must match the request, member and window.

For a weekly local archive set `learn: {retro: acme}` on the carrier. Its first successful daily count after a UTC
week ends publishes four completed weeks to `learn/retro/acme/<last-Monday>.json` beside the crew file. The archive
uses local members only and lists omitted remote members. A busy or unavailable local crew defers publication until
the next daily count. An existing report stays intact. The weekly model pass is independent. Leave `retro` unset to
disable the archive.

**Share a verified lesson.** From the receiving crew run
`zmina learn share [node/]crew LS-1 --as dispatcher [--json]` as owner. Review the exact instruction, source commit
and destination, then repeat with `--approve <receipt>` to file one new, scope-undecided lesson for local triage.
The receipt binds the source, rule, revision, destination and role. Repeating it reuses the candidate. A rule already
recorded another way blocks import. Normal destination triage and merge settings govern any subsequent adoption.

The source must be a reusable rule landed by zmina, past its configured probation and free of recorded relapse.
The local instruction branch must include the landing commit. Its patch must add the exact rule in the recorded
Markdown file and the branch must still contain that line. A rewrite or stale checkout may therefore withhold a
rule. No fetch runs. The command checks both crews' lesson scans. The peer read `zmina learn export-lesson LS-1
--probe <request>` returns only the selected eligible rule and provenance. The source explanation, task and file
path stay local. The command never edits instruction files or sends a rule into a role's session.
