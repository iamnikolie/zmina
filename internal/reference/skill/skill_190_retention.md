## Retention — what the ticker moves to the archive

Stores that only grow are kept down by a pass the ticker runs once every 24 h (`retention: 30d`, or
`45d`, `90d`; at least 30 days; `off` turns it off; default 30d), after the beat's locked steps. It holds no state
lock for its work (its own `retention.lock` file keeps two passes apart; it only tries the state lock, without waiting,
to drop the old delivery cards from the files no delivery has written to lately, and leaves them to tomorrow when it is
held), is stamped by its own small file `retention.json`, stops
at a 60 s deadline (what it did not reach waits for the next pass) and fails nothing: a problem is a line in the
beat's output. It moves, never deletes, into `archive/retention/<yyyy-mm>/` beside the crew file: the `handoffs/<task>/`,
`results/<task>/` and `checkpoints/<task>/` directories of tasks closed (done or dropped) longer ago than the span (a
directory no task names moves when its files are that old; a note `archived.txt` in an emptied `results/` or
`checkpoints/` directory says where its files went; `task result`, `task checkpoint` and `task show` read them there,
read-only, and a note whose files are gone from the archive is an error naming it); the files of `releases/` and
`restarts/` older than the span that `state.json` does not name; finished report records (every revision read by its
destination or superseded, all envelopes queued, nothing new for the span) from `messages/` to `messages/archive/`,
where `lines receipts show <id>` still finds them. What an open, waiting, parked or recently closed task points at stays, and
so does everything while a task file does not read. `reads.jsonl` loses the lines older than the span to
`archive/retention/<yyyy-mm>/reads.jsonl`; `tick.log` and `courier.log` past 5 MB are cut to their last 1 MB; a role's `rotations/<role>.jsonl` (Rotations) goes whole once nothing was written to it for the span, and one past 1 MiB whose newest rotation is closed is set aside as `<role>.jsonl.old`, replacing the one set aside before it. One `retention` event in
`zmina log` carries the counts. `zmina sys retention --dry-run` lists what the next pass would move.

