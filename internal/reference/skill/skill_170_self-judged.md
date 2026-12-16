## Self-judged — where a role judges its own case

zmina keeps the author, the reviewer and the verifier apart, and a role cannot set its own restart keys or its own done check.
Some places still let a role judge, authorize or measure its own work. zmina shows them and refuses none of them. A role is
its own judge when it, or another copy of its seat (`dev#2` for `dev`), sets what its work is measured by or records the word on it.
`zmina doctor` has a `self-judged` line for each place, with what stands in it now (`none now` when nothing does). It warns when
something stands in a place, except a guarded one, and it never fails. A task or ask file that does not read is in no count: a
warning `counts partial: 2 files did not read (task T-5.json, ask A-9)` says so.

- **check after merge the task's own role set**: `task after-merge` by the task's role. It still runs and its pass shows
  self-set (After merge). Counted: tasks, closed ones too, whose check waits to run.
- **criteria the task's own role wrote**: `task new <own role> --criteria` or `task set --criteria` by the task's role
  (`criteria_by`). zmina does not read the result against them.
- **tasks a role handed itself**: `task new <its own role>`. The role does the work, writes the result and closes it.
- **tasks done on the worker's word**: no check in force (none of its own, and no crew `done_check` that reaches it) and no review
  on the close (`auto_review` off or naming no reviewer, or no worktree). A review task (it closes on a verdict) and a sweep
  are not counted.
- **decided items a role recorded on its own task**: an open `todo decided --task` whose role is the task's.
- **asks a role answered or closed on its own**: `todo answer`, `yes` or `done` by the role that asked, on an open task. The
  owner's word is then only in the role's account.
- **the dispatcher's own tasks**: it sets their check, may close past it, and its close makes no review.
- **criteria set before zmina kept who set them**: shown only while some are left.
- **lessons that reach their filer's own seat** (`applies: role` or `every`, not yet merged): guarded, since the owner's merge of
  the lessons draft applies each one, so the line stays ok.

A task keeps who set its criteria as `criteria_by` (the caller of the `task new` or `task set` that wrote them, `hand` for the
owner, `scout <watch>` for a scout's; cleared with them; a move takes it along) and who set its own check as `check_by`. `task
show` names who set each check: the criteria (`criteria (set by the owner):`), a task's own check (`check:` and `checked:` end in
`· set by the dispatcher (lead)`; a crew's check is the crew file's and says nothing more) and the check after merge (`· set by
the author (dev): self-set`). The words are `the owner`, `the dispatcher
(<name>)`, `the author (<name>): self-set`, `another role (<name>)`, `zmina` (the ticker, a review it made), `the crew file (scout
<watch>)` or `nobody known (not kept)`. A task its own role made reads `by dev (handed itself)`. A closed task's `checked:` line
names who had set the check that ran, as the close kept it with the run (the closure's `check_by` and `check_role`): a check set
or cleared, or a role changed, after the close says nothing of it, nor does closing it again to say more, which runs nothing and
keeps them. For a task written before zmina kept who set them, `task show`
and the doctor read the setter from the log: the last `task set` that changed them, else whoever made the task; for the check a
closed task ran, only the log up to the start of that run (kept on the closure; a close again to say more keeps the first run's), and unknown when no start was kept, no close to `done` after the run is in the log, or a line that may have changed the check came between the two. That is shown as `…, from the log)` and is never written back. The log is read
only where it is sure: a change line is its parts joined by `, `, and a note, a title, a project, a url, an `on` or a check's
command is free text that may itself say `, criteria: 1`, so a `criteria:` or `check:` part counts only when every part before it
is zmina's own words (the state, `role <name>`, a budget, a field cleared, the criteria before a check; not an `on`, not even
`on the owner`, which an `on` of free text may start with). A line
where it could be free text makes the setter unknown from there on (`nobody known (not kept)`), until a sure change after it. The
role is `$ZMINA_ROLE`, as everywhere: a process that names none passes as the owner.

