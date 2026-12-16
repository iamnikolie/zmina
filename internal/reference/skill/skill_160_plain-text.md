## Plain text — what the owner reads

Every record has two layers. The roles' own text (title, why, done check, brief, handoff, findings) is what they read and
write as before. The owner's is a few short lines in his language with no ids, paths, hashes or commands: zmina makes it
with a small model (haiku) once for each version of a record, keeps it in `plain/` of the crew's state, and the board shows
it; the roles' text is folded under it. A record that changed, or a new language, is made again.

- a work: what the owner gets (one sentence), its done check as lines for him, and why the check is unclear when it is;
- a step: what it is doing while open, what it did once closed, and which done-check lines its handoff showed met;
- an ask to the owner: the question, its options in the asker's order, the recommendation.

The same pass splits a work's done check into EARS lines (`When …, … shall …`), each with how it is checked. A step's
packet gives them after the done check (`line by line: 1) …`), and a review's asks which of them the change meets; only
while the done check reads as it did when they were made.

An active step shares its activity line across works. A closed step has a separate interpretation for each work.
The page counts marks only on a done step against that work's exact ordered checklist. For automatically
delivered work, the author's handoff, links and marks use the revision recorded at closure. Editing a task
result later leaves the delivery unchanged. Work without a recorded proof uses the current handoff.
An older entry without a work and checklist binding contributes no marks. The next index refreshes live entries
within the usual budget. A shared step can take more than one place in that budget.

Each line is checked without a model: no id (`T-12`), no commit hash, no path or file name, no command or flag, within
its length. A refused answer is asked for once more with what was wrong; then the record is kept as failed and the board
shows the roles' text until the record changes. The links a step handed over are taken from its handoff without a model.

The ticker starts a run every two minutes (`plain/run.log`), up to 12 records a run: works first, then steps going, asks,
steps closed, newest first. None while the Claude plan is held. The machine's `~/.zmina/ui-settings.json` sets
`plain_cap` in dollars per day ($3 by default, 0 to turn off). Past the cap, the rest waits until the next day.
The language comes from `lang` in that file, then the crew's `owner_lang`, then English.

The `/api/dispatch` endpoint also translates standing orders, notes and routes. A request starts a background run
for the crew file and language if missing, with English available while it runs. The result is cached in
`plain/dispatch-<lang>.json` and shares the daily cap. English needs no run.

| Command | Does |
|---|---|
| `zmina plain index [<id>...] [--max <n>] [--dry-run]` | make the plain text of live records that lack it now (open works and those closed today, their steps, owner requests excluding quiet receipts), or of only the records named. `--max` sets the limit (default 12). `--dry-run` lists them and runs no model |
| `zmina plain show <W-n\|T-n\|A-n> [--work W-n]` | the cached text as JSON. For a closed step select a parent with `--work` or read the first available parent in task order |

