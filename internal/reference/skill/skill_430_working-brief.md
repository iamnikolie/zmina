## Working brief — what a fresh session reads

A task that fills a conversation is restarted fresh from its note (The ticker, item 7); a fresh session that then reads
the big documents whole (a design, an issue, earlier notes) fills the next one as fast. The working brief is the short
file it reads instead. With `task_brief` on (the default; `task_brief: off` in the crew file: none of this), the request
for the note (`[zmina] restart: …`, and the `restart ahead: …` ask) also asks each task's brief, before its checkpoint,
which stays the turn's last write: one file at `<crew dir>/notes/<T-n>/brief.md`, at most 20000 characters (the rules
the task needs, what is left of the design or the issue as short excerpts with `file:line` pointers, the decisions, the
commands, the traps; volatile state only as a pointer and the command that shows it). The first time it is written,
after that brought up to date. A note already saved does not skip the ask while a task has no brief recorded and on disk:
a checkpoint saved since the last turn began is the note only with its brief (the ask ahead, `restart ahead: …`, too).

`zmina task checkpoint` saved while that file is there records its path on the task (`brief` in `tasks/T-n.json`;
`task show` prints `brief: <path> …`), and says on stderr when it is over the cap: `zmina: T-5 brief … is 26000
characters, over its cap of 20000: cut it to what a fresh session needs` (the checkpoint is saved all the same). The same
checkpoint text saved again with a brief newly recorded counts as saved now, so the restart that asked for both goes on.

Every handoff packet of a task with a brief on disk names it first: `"brief": "<path>"` is the packet's first field,
and its instructions open with `Working brief: read "<path>" first, with the latest note; read them instead of the
design documents, the issue or earlier notes whole, and open those only at the file:line the brief points to.`, plus
`The brief is N characters, over its cap of 20000: cut it when you next save a checkpoint.` when it is. A brief whose
file is gone is not named; a crew with `task_brief: off` names none.

