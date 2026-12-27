### Criteria — what the owner writes for work read by meaning

Some work is judged by what it says, not by facts zmina gathers (a knowledge card, a proposal). For such a kind the owner
writes the criteria once, and a checker holds a draft to them and to nothing else, when someone runs `criteria check` or
when a role asks a typed question about its draft (`todo add --rule criteria:<kind> --draft <path>`; Rules, A kind read by
meaning: the draft marked, accepted by the rule, sampled to the owner). Nothing is accepted by itself unless the owner set
the kind on (`rules: {criteria: {<kind>: on}}`, by his hand); without criteria, a typed ask and a `criteria check` nothing
runs.

- `zmina criteria set <kind> --file <md>` (`--file -` reads stdin) writes the text as the kind's next version and prints
  `criteria <kind> v<n> <sum> · <bytes>`, the sum the first 12 characters of its sha256 (a verdict will keep the whole sum
  and the version). The owner's hand only: a role (`$ZMINA_ROLE`, or a Codex session that cannot be told from a seat's) is
  refused, as `crew push` is, since a role that wrote the criteria would judge its own case. Text equal to the latest
  version's writes nothing (`unchanged`), except the version's record when it has none (below). The text is UTF-8, not empty, at most 64 KiB; a kind's name is a lowercase word of
  letters and digits with dashes inside, at most 40 characters. A new version is a `criteria-set` event.
- `zmina criteria ls`: a line a kind, its latest version, sum, age and how many versions.
- `zmina criteria show <kind> [--version <n>]`: the head line (version, whole sum, age) and the text, the latest version
  unless `--version` names one.
- `zmina criteria drafts [<path>] [--kind <kind>] [--all]`: the drafts typed asks are about, newest first, a line each:
  the ask, its kind, the mark, the path, its age. The mark: `draft` while the ask is open (the draft is not accepted yet:
  its readers wait or read it as a draft), `accepted by rule criteria:card v1` (or by whoever answered yes, or `by <role>`
  for a role's own decided item, or `(its recommendation, unanswered)` after a lapse), `not accepted` otherwise, `not
  accepted (the owner on A-7)` when his answer in words to its sample or his redo of its decided item said the rule was
  wrong; `· changed since` when the file is no longer the text asked about, `· gone` when it is not there. Open ones by
  default; `--all` every one; a path lists every ask about that file.
- `zmina criteria checks <kind>`: the kind's checks, newest first: number, age, criteria version, outcome and criteria met
  (or the error), author (family) by the checker's family, the ask and task it ran for, the draft. A check run for a typed
  ask still open in shadow says `outcome kept until A-n is answered`: the verdict it leads to is hidden until then.

- `zmina criteria check <kind> <draft> [--task T-n] [--author <role>] [--model m] [--budget usd] [--json]` holds the draft
  (a UTF-8 file, at most 256 KiB) to the kind's latest criteria:
  - **The criteria, numbered by zmina.** Every list item that starts at a line's first column (`- `, `* `, `+ `, `1. `,
    `1) `) is one criterion, numbered from 1 in the order written; lines indented under an item are part of it; headings and
    paragraphs are context, handed over whole but answered by no number; a fenced block is never an item. Criteria with no
    such item, or more than 64, are refused before anything runs, and so are criteria the owner's `criteria set` did not
    write (a version file it has no record of, or rewritten since): no checker is run on them, nothing is kept.
  - **The checker is of the other model family than the author's.** The author is the role that runs the check (a role
    checks its own drafts), or the one the owner names with `--author`, or the role of `--task`; a Codex role's
    (`runtime: codex`) draft goes to Claude (`claude -p`), a Claude role's would go to Codex. Never the author's own family:
    no fallback when that CLI is missing; the check is kept as `error`.
  - **Only a checker held to a spend cap and to the two texts runs.** Claude is: `claude -p` stops itself at
    `--max-budget-usd`, and `--restricted --tools Read --permission-mode dontAsk --safe-mode --strict-mcp-config` leave it
    Read alone, confined to the run's directory, with none of the namespace's CLAUDE.md, memory, skills, hooks, plugins or
    MCP servers. Codex is not: `codex exec` has no spend cap and its read-only sandbox reads the whole disk. So a Codex
    checker is never started: the check of a Claude role's draft is kept as `error` (`not run: codex exec has no spend cap
    …`), and such a draft's typed ask always goes to the owner. The check keeps what held its checker (`bounds`); a check
    without it never leads to a yes.
  - **Given only the two texts.** The prompt holds the numbered criteria, the criteria's text and the draft, marked as data;
    the checker's working directory is a fresh one holding `criteria.md` and `draft.md` alone, removed after. Never the task,
    its conversation, its result or the crew. Claude runs as above, no session kept, under the crew's namespace (its login).
  - **Schema, low effort, budget.** The answer is JSON held to a schema: for each number `pass` and `quote` (the draft's
    words that decide it, 3 words or more, at most 200 characters), no field for reasons. It runs at effort `low`, stops at the budget by
    itself (`--max-budget-usd`, default $0.50, at most $5) at model `sonnet` unless `--model`; a deadline of 10 minutes
    bounds a run that hangs. `--author`
    naming another role, `--model` and `--budget` are the owner's hand (a role is refused, as for `criteria set`): a role
    that picked them would pick its own checker.
  - **The outcome.** `pass` (every criterion met), `fail` (at least one not met; one the draft alone does not show counts
    as not met, and so does a pass with no quote, one under 3 words or one that is not the draft's own words, spacing aside: kept with
    `why`, printed after the quote; the draft goes to the checker fenced in a tag named by its own sum, which nothing in
    it can close) or `error` (the run failed, hit its budget or deadline, or answered outside the schema: missed a number,
    named one twice or one not there). An error is never a pass. The command prints `criteria check <kind> <n>: <outcome> ·
    criteria v<k> <sum> · checker <family> [<model>] for <author> (<family>) [· $cost]` and a line a criterion (`pass` or
    `fail`, the number, the text, the quote); `--json` prints the kept check. Exit 0 on pass and fail, 1 on error (the check
    is kept all the same). Each check is a `criteria-check` event.
  - **The sums are compared, never trusted.** A check keeps the criteria version and the sha256 of the text the checker
    read, and the draft's path and sha256. Read back after the run: a version file or a draft that changed while the
    checker read them makes the check `error` (`changed during the check: …`). A later reader holds a check to the files the
    same way (a version file is read-only, but a role can still chmod it).

Kept beside the crew file in `criteria/<kind>/v<n>.md`, a file a version, written once, read-only, never rewritten or
removed by zmina, so a sum a verdict names is text still there; beside each, `criteria/<kind>/set/v<n>.json`, the record
`criteria set` keeps of it (`{n, sum}`, written once, read-only). A version file no record matches (a role wrote it by hand)
or whose text is no longer the sum its record names (rewritten since) is not the owner's: no checker reads it, the rule's
fact `criteria by` fails, every ask of the kind goes to the owner, and `zmina doctor` warns (`criteria: card v2 was not
written by zmina criteria set …`) with the `criteria set` that makes the text his (the same text set again records it).
Checks in `criteria/<kind>/checks/<n>.json`, a file a
check, written once, read-only. A crew with no criteria has no such directory and behaves as before. A change to the
criteria store, its checker or the flow that accepts by them (`internal/criteria/`, `internal/cli/ruling/criteria*.go`) counts as a change
to the rules for the accept rule, as does one to the rest of the rules engine (Todo, Typed asks in shadow): such work is
always the owner's to take.

