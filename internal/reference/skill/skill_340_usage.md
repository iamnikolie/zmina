## Usage

`zmina usage [--since 24h|7d] [--by role|task|model|day|crew|trigger|how|ctx|tool] [--role r] [--all] [--json]` — what the
work cost, from the transcripts: each API reply once (also when a transcript is reached under two names, through a linked
project directory, or lies in two directories, a resume having copied it), a role's copies (dev#2) with it, a subagent's
replies with the session that started it (`SUB` counts them). A day (`--by day`) is a day of the crew's `timezone:`, else
of this machine's. Columns: turns, `WAITS`, tokens, `CACHED` (the share of the prompt read
from cache), `REREAD` (cache reads over cache writes: how many times a token put in context was read again), `$ API`, `$/TURN`, `CTX` (the context a turn carries on average; `!` past 200k — most of such a
turn's price is reading the conversation again: compact or restart the role), `MODELS` (the model mix by dollars,
from each reply's own model), and for `--by task` `HOW`. A totals row `all`. Under the table, the cost by what it
paid for: `Of the cost: cache reads 60%, cache writes 17%, output 18%, input 5%.`

- **Context bands** (`--by ctx`): rows by the context a turn carried (`0-100k`, `100-200k`, `200-350k`, `350-500k`,
  `500-700k`, `700k+`), in that order, with `%TURNS` and `%COST`: what share of the cost the long turns take, so what a
  lower `context_max` or restart threshold would save. Mixed models make the bands uneven; `--role r` reads one role.
  A peer older than this has no bands: its turns are `?`.
- **What fills the context** (`--by tool`): not dollars but what the tools' results put into the conversations, which
  every later turn reads again until a compaction or a restart. Rows by tool kind — `Read`, `Grep`, a shell command
  by its first program after `cd …&&` and `VAR=…` (`Bash: cat/sed/head/tail`, `Bash: git`, `Bash: grep/rg`, …; zmina's
  own by subcommand, `Bash: zmina task`; a leading `zmina ack …&&` is skipped for the command after it) — with `CALLS`, `CHARS` (the results' text, about 4 a token), `%CHARS`,
  `OVER 20K` (results over 20k characters) and `IMAGES` (a picture's data is not text; it counts apart). A subagent's
  tools count with its session. Kinds under 1% with no big result and no image share one row; `--json` has every
  kind. A `cat` the read guard answered with an outline still counts as `cat`. `--all` asks the peers too; one older
  than this is `missing`.

- **Waits** (`WAITS`: turns and their dollars; `waits` and `wait_cost` in `--json`): the turns spent polling. A wait
  is a Bash call in the foreground that waits — a `sleep` of 20 s or more, an `until`, `while` or `for … do` loop that
  sleeps, `kubectl rollout status`, `gh run watch`, `gh pr checks --watch`; a here-document's body is not read. Waits
  with at most three calls between them (the look at whether it is done) and no new prompt are one polling chain. Its
  first wait and look cost what a background wait costs too (woken once, one look), so from its second wait on the
  reply after each wait is counted, and the reply after a look of its own that came before it (a look inside the
  wait's command, `sleep 60; gl pipeline show`, spends none): each read the whole conversation again only to
  see whether something was done. A call with `run_in_background` and a Monitor are never waits: that is how the
  boot's wait rule says to wait. The column shows whether the rule is kept. Claude transcripts only (Codex token
  events carry no tool calls).

- **$ API is API-equivalent**: what the same tokens would cost at API rates; the crews run on a subscription. Each
  reply is priced by its model, its 5-minute and 1-hour cache writes apart, its fast mode and web searches. The
  price table is built in with its date; `~/.zmina/prices.json` overrides it model by model
  (`{"date":"2026-12-01","models":{"claude-opus-5-5":{"input":4,"output":20,"read":0.2}}}`, dollars per
  million tokens; cache writes default to 1.25× and 2× input). A model the table lacks is shown as `unpriced`,
  never guessed; a dated snapshot (`…-20251001`) is priced as its model. usage says when the table is over 120
  days old.
- **Tasks** (`--by task`): a reply belongs to the task whose worktree it ran in (`cwd`), else to the one task its
  role held at the time — from handed or opened to done, dropped, parked or handed on, from the event log
  (`window`); a role holding several at once gives `shared T-3+T-5` (to none of them alone), one holding none
  `untasked` (the dispatcher's coordination is there). A session that is no crew's role but ran in a task's
  worktree (the owner's own, a headless `claude -p`) counts as `(outside)`. `task show` prints the task's line:
  `cost: $12.40 API-equivalent · 312 turns · opus-5.5 94% · haiku-5.5 6% · by cwd 80% · window 20%`, with what it
  shares with other tasks held at once.
  After a `was:` rename, a counted Claude transcript can also match a closed task window under the old name.
  The task must record that exact conversation in the crew and namespace during the window. A reused session
  name alone never adds a match. Overlapping matches stay shared and a worktree match still comes first.
- **Triggers** (`--by trigger`, with `--role dispatcher` the coordination bill): what started the turn —
  `owner` (typed at the prompt), `dispatcher` (a message from the crew's dispatcher session), `peer` (from any
  other session), `handoff` (`[zmina T-5] …` typed in), `schedule`, `notice` (zmina's own lines: health notes,
  idle and release notices), `remote` (another crew, `zmina send <node>/<crew>`), `delivery` (a line zmina delivered on the
  role's own channel that is none of those: another role's `zmina send`, joined lines of several kinds, a
  doorbell), `agent` (a background agent finished), `compact`. A line behind zmina's channel tag
  (`[zmina:<tag>] …`), one, several joined as `1. … 2. …`, or a doorbell, is told by its parts on a Codex role and
  a Claude role alike: all of one kind keep it, otherwise `delivery`; a chat-shaped part makes the turn `owner`
  here (usage only: restarts wait on the owner's receipts, never on a delivered line). A message that only starts
  with `1. ` or quotes `[zmina` is the owner's. Codex turns recorded before this version keep their old trigger, and
  a running Codex bridge classifies the old way until its role restarts, so the per-trigger series steps at the
  upgrade.
- **`--all`**: every crew under `~/.zmina`, and every mesh peer with an address of its own, asked over ssh for its
  crews (`zmina usage --all --local --cells`); one table, crews named `<node>/<crew>`. A peer that does not answer
  (down, or a zmina older than this) is listed under the table as `missing:` with why.
- **Budgets**, in API-equivalent dollars, none by default: a role's `budget:` in the crew file is per day (its
  copies with it; a day of the crew's `timezone:`, else of this machine's), a task's `--budget` for its whole life
  (its own turns, not the ones it shares). Every ten minutes the ticker checks them — and reads nothing while none
  is set — and tells the dispatcher once per crossing: `budget: dev spent $23.10 today (API-equivalent), over its
  $20.00 a day`, `budget: T-5 (dev) cost $52.00 so far (API-equivalent), over its $50.00`. A note, never a stop.
  `task show` says `within` or `over its $50.00 budget`.
- **Restarts**: under the table, how often roles were restarted fresh in the window (see The ticker, Restart), by
  role, a copy's with its role's, and what for: `Restarted fresh 4 times: backend 2 (context 1, idle 0, task done
  1), dev 2 (context 1, idle 1).` (`task done` only when there is one) Where the rotation records say how they ended (Rotations), so does the line: `dev 3 (context 2, idle 1; rebuilt 1, lost 1, open 1)`, each restart matched to its record by role, reason and the time of its start, and `no record 1` for one that has none (said only when some have). `--json` has them as `restarts` (role, when, task, why, `outcome` when there is a record);
  `--all` asks the peers for theirs.
- **Morning line**: once a day, on the first beat past the crew file's `morning:` (default `08:00`, `off`) in its `timezone:`, the
  ticker tells the dispatcher yesterday in one note: `morning: yesterday $65.67 API-equivalent, 1154 turns, 5.8 h at
  work (1.9 sessions at once); context per turn: devops 176k, dispatcher 95k, …; filled by cat/sed/head/tail 25%,
  git 24%, Read 17%; jumped: devops context 127k -> 176k; compacted 3 (zmina usage --since 24h, --by ctx, --by
  tool)`. The four costliest roles' context; `jumped` names a role whose context per turn grew by a quarter and
  30k or more, or whose price per turn grew by a quarter and a cent or more, from the day before (30 turns on
  both days at least). It runs on the crew's home node only (on an unplaced crew, as before). Replies to notices, including doorbells whose stored inbox body contains only notices, are excluded from cost, turns, hours and tool fills; mixed doorbells and missing or unreadable bodies remain work; ordinary `usage` still counts them. Nobody at work yesterday, or only notice replies: no line. The state keeps the day told (`morning_day`).
- **Review findings**, under the table, when `auto_review`'s verify decided on rejects whose review closed in the window (Review,
  Verify): `Review findings: 8 in 3 verified rejects, 4 held back (50%): unconfirmed 2, cosmetic 1, fixed 1; unverified 1 reject (0
  findings sent as written); held back by reviewer: dev2 0/3, reviewer 4/5.` Read from the review tasks' `review.verify`; `--role r`
  is that reviewer's; `--json` has them as `review_findings`; `--all` asks the peers too (one older than this has none).
- **Asks**, under the table: each role's questions to the owner in the last 7 days, whatever `--since` says, against its
  `ask_budget` where it has one, and how many of them lapsed unanswered (Ask budget), the most
  asked first: `Asks to the owner, last 7 days: dispatcher 9 of 20, dev 3 of 8 (1 lapsed unanswered), planner 2, devops 0
  of 2.` A role that asked nothing shows only with a budget; none at all, no line. Only what a role put to the owner itself
  counts (`budgeted` in the ask's file), an instance's with its role's; `--role r` is r's role; `--json` has them as `asks`
  (role, asked, lapsed, budget); `--all` asks the peers too (one older than this has none).
- **Planted defects**, under it, when `auto_review`'s plant decided on planted reviews in the window (Review, Plant): `Planted
  defects: 2 caught of 3 (66%), 1 unread (the findings did not split); by seat: dev2 1/1 (1 unread), reviewer 1/2; by model:
  gpt-6 1/2, opus 1/1 (1 unread).` Each score is caught of caught and missed; a void plant scores nothing. A reject that passed
  because its only finding was the plant is not among the review findings above. Read from `plants/<review>.json`; `--role r` is
  that seat's; `--json` has them as `plants`; `--all` asks the peers too (one older than this has none).
- **Hours and compactions**, under the table: `At work 60.6 h wall-clock, 152.1 session-hours: 2.5 sessions at
  once.` — a role (a copy apart) is at work in a 5-minute stretch it replied in; wall-clock is the stretches of any
  counted role, each once (`--role r`: that role's). `Compacted 61 times: dispatcher 40, zmina-dev 8, …` — the
  conversations compacted in the window, by role. `--json`: `wall_hours`, `session_hours`, `compacts` per row. A peer
  older than this adds no hours or compactions.
- Not counted: transcripts Claude Code no longer keeps, and headless runs outside every task's worktree.

