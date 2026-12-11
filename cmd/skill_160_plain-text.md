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

Each line is checked without a model: no id (`T-12`), no commit hash, no path or file name, no command or flag, within
its length. A refused answer is asked for once more with what was wrong; then the record is kept as failed and the board
shows the roles' text until the record changes. The links a step handed over are taken from its handoff without a model.

The ticker starts a run every two minutes (`plain/run.log`), up to 12 records a run: works first, then steps going, asks,
steps closed, newest first. None while the Claude plan is held. The cost a day is capped for the machine: the cockpit's
Settings (`plain_cap` in `~/.zmina/ui-settings.json`, dollars a day; absent: $3; 0: off); past it the rest waits until
the next day. The language is the cockpit's choice, else the crew's `owner_lang`, else English.

The dispatcher's rules on the board are said the same way, for the whole crew file at once and not record by record: the
texts of its standing orders, notes and routes, once for each version of the crew file (its sum and the texts as zmina words
them) and each language, kept in `plain/dispatch-<lang>.json`, in the same daily spend and cap. The cockpit starts that run itself, in the background, at
the first look of the dispatcher's page that lacks it, never from `zmina plain index`, and shows English until it is made
(The ui page, the dispatcher's page). In English nothing is made.

| Command | Does |
|---|---|
| `zmina plain index [<id>...] [--max <n>] [--dry-run]` | make the plain text of the live records that lack it now (open works and those closed today, their steps, open asks to the owner), or of only the records named; `--max` how many at most (default 12); `--dry-run` lists them and runs no model |
| `zmina plain show <W-n\|T-n\|A-n>` | the plain text kept for a work, a step or an ask, as JSON |

