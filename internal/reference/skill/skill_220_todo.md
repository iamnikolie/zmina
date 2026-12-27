## Todo — what waits on the owner

One list of what only the owner can answer: the dispatcher's **asks** — a `decision` (a question with its
recommendation and a one-line reason) or a `check` (something only the owner can do) — and every task in state `waiting`, with its note (one that waits `--on` a name: only when the crew
file's `owner:` lists that name as the owner's, any case, with or without `@`). One file per ask in `~/.zmina/asks/A-<n>.json`, written
alone like tasks; a typed ask also holds `rule` (kind, `answer` yes or owner, its facts; crew file `rules:`), one without reads as before. An ask file that does not read is on no list: `doctor` names it (`asks` line) and the ticker tells
the dispatcher once, as for tasks. An ask with `--task T-n` about a waiting task is that task's question: the two show as one item
(the ask's question and recommendation, the task's note). Order: items that block a role first (a waiting task
blocks its role while that role is up and idle; an ask with `--blocks`), then the decides (`--decide`, and every ask about
security, `--security`, first among them), then the overdue ones (older than 24 h), then the rest; in each group by kind — a security ask, a decision, a task waiting on the
owner, a check, a parked item back — then oldest first.

Work completion notices appear as `result` after requests in `todo ls`, newest first. For JSON readers they remain
`check` items with `quiet: true`. They stay readable in Todo under Results until seen or set aside. They add
nothing to the waiting or overdue counts and trigger no push. The Telegram hub lists them separately in `/todo`.
Use `todo done A-n` to acknowledge one. A manually raised check about the same work still counts as a request.

**Two classes.** An ask is a **decide** (`todo add --decide`; one about security is one whatever it says) when only the
owner may settle it, now: it cannot be taken back, it is about security, money, keys or access, or it leaves the crew. A
decide reaches him at once (a plugin shows it as its own message with its answers to tap), is told again a day and three
days on, never lapses, and `todo ls` marks it with `!` after its kind (`decision!`, `check!`; `decide` in `--json`).
Every other ask `todo add` makes is a **look**, and its file says so (`"class": "look"`): a plugin keeps it for the
owner's daily digest, it is not told again, and unanswered for the crew's `ask_shelf` (default 7d; `off`) it **lapses**
on the beat: a decision with a recommendation takes it (state yes, answer `lapsed after 7d unanswered: the recommendation
is taken`), any other is set aside (ignored, `lapsed after 7d unanswered`); the dispatcher hears it from zmina as an
answer (`zmina: A-3 · lapsed after 7d, recommendation taken: <rec> — <text>`), a waiting task it was about leaves the
owner's todo either way (answered, or set aside: the task stays as it is, its turn is the dispatcher's), event `lapsed`;
`--json` gives a look's `lapses` time. The close and what it owes (the task settled, the note) are one write to the ask's
file (`lapse`, cleared once both are done): a note the dispatcher's full queue refused, or a task file that did not write,
is tried again on each beat until it is done (events `lapse-note-waits`, `lapse-failed`), though the ask is closed. The note counts as told only once it is saved in `state.json`: a state that fails to save keeps the debt, and a note the dispatcher already has (in his queue, or delivered and waiting for his ack) is marked told, not queued again. A reminder that rang and a parked item back never lapse. An ask with **no class**
never lapses either: one written by a zmina from before the classes (it may be a question that must not be answered by
default: money, keys, what cannot be taken back), or one zmina makes itself (a reminder, a limits hold, the lessons MR),
which it closes itself. Plugins are told it with no class. `todo edit <id> --decide` makes an
ask a decide, `--decide=false` a look — the dispatcher corrects a role's choice, or classes an old ask — and a look made so
by an edit has its shelf from then (`looked` in its file), so an old ask is never taken by default the beat it is classed.
A plugin told of an ask is told again at once when its class changes (`class` says the new one). A decide past its
`--until` is never taken by default either, whatever it recommends: it stays open for the owner, and the asker and the
dispatcher are told once that it waits (see Until). Long conversations and
a lessons run's questions are no ask at all: they are hygiene, the dispatcher's (see the crew file and Lessons). A crew with `owner_lang: ru` tells every role to write the title, text, recommendation, reason and
options of what it puts on his list in that language.

**Checked.** An ask can be out of date before the owner reads it. A role that did not ask it compares it with the source
itself (the database, the merge request, the log; not another role's word) and records what it found:
`todo checked A-3 --verdict holds --evidence "MR 12 is still open, head 1a2b3c"`. `holds`: the facts in the ask are so;
`wrong`: they are not (`todo edit` the ask first, then check the new words); `unknown`: the source could not be read, which
is never `holds`. It answers nothing: the ask stays the owner's, and its class and lapse stay as they were. `todo ls` says
`checked: holds` beside who asked, `--full` and `show` the evidence, `--json` has `checked` (`verdict`, `evidence`, `by`,
`at`), a plugin's event `checked` in one line. A new check replaces the last. An edit of the ask's words (text, title,
recommendation, options, reason) clears it. An ask nobody checked has none, and reads as before.

**The crew's checker.** `checker: verifier` in the crew file names the role that does this for the crew. It alone may check
a decided item: `holds` there says the decision was the role's to take and its reason is so in the source, `wrong` that it
was not the role's or the reason is not so. A decided item the checker found to hold is off the owner's list (`todo ls`,
`--json`, the page, what plugins read): he sees the ones found wrong, `checked: wrong` beside them, and the ones nobody
checked. `todo ls --all` shows them all; `zmina show A-n` and his redo (`todo answer A-n`) work as before, and the item
still closes after its week. A crew with no `checker:` hides none, and a check of a decided item is refused there.

**Until.** `todo add --until HH:MM|<span>` says when the asker wants the answer by. `HH:MM` is the next such time on the
crew's clock (its `timezone`) at least 2 h ahead: `--until 18:00` given at 15:59 is today's 18:00, at 16:01 tomorrow's
(a day whose clock skips that time in a DST change has none; one that reads it twice offers both).
A span is now plus it, read as an alarm's `+6h` is (`6h`, `90m`, `2d`, `1h30m`; `+6h` too). The ask's file keeps it as an
absolute time (`until`); `todo ls` says it in one clause (`until 18:00`, or `until Thu 18:00` on another day), `--json`
and a plugin's `ask` event as `until` (RFC 3339). A value it cannot read is refused with a message and makes no ask; an
ask given none, and one written before it was kept, has no `until` and reads, shows and is written back as before.

When the beat finds an open decision at or past its `until` (a decide too; never before it, on the ticker's clock), it
acts once. A look with a recommendation **lapses**: closed as if the owner said yes (state yes, answer `unanswered until
18:00: the recommendation is taken`, no closer: zmina, not the owner), a waiting task it was about answered (`zmina
(lapsed)`), and the recommendation recorded as a decided item of the role that asked, by `zmina` (`Took A-3's
recommendation «blue», unanswered until 18:00: <text>`, reason `… taken by lapse, not by the owner`), event `lapsed`. The
dispatcher hears `zmina: A-3 · unanswered until 18:00, recommendation taken: blue; the owner can still change it — <text>`,
and the role that asked, when it is another and up, one tracked line about the ask's task (`[zmina] Your A-3 («<text>»)
was not answered until 18:00: its recommendation «blue» is taken, as a decision the owner can still change …`); the note
ends `; dev, who asked, is told`, or `; dev, who asked, is down: send it this`. **The owner redoes it** by answering the
decided item (`todo answer A-9 "<words>"`: the dispatcher hears `redo`); an answer to the lapsed ask itself is refused,
and the refusal names the decided item. Without a recommendation the ask stays open for the owner, answered for nobody,
and the same two are told once that it is `unanswered until 18:00, and it has no recommendation to take: it stays open
for the owner`, event `until-passed`; so does a decide whatever it recommends (`… and it is a decide, never taken by
default: it stays open for the owner`). Either way the ask's file keeps when (`passed`), so a later beat, a restart or a
`todo` command never acts or tells again, and what is still owed (a note the dispatcher's full queue refused, the line
for the asker) waits in its `lapse` and is tried each beat as at the shelf. A decision with an `until`, a look too,
never lapses at `ask_shelf`: its own time decides, and one with no recommendation stays open for good. A check, a crew
push and an ask with no `until` never lapse so; `ask_shelf` and the classes above still decide those. A plugin hears a lapsed ask closed as
it hears any close.

A reminder for the owner (`zmina remind`) lands here as a `check` when it
rings, from whoever set it; a parked item set to come back (`later add --until`) as kind `later` (Bring back,
Later, Discard). A check that stands for parked items — its title (else its text) names `L-n`, as a reminder about one does —
closes on the ticker's beat once every item it names is closed (done, `L-3 done, L-5 taken T-9; zmina closed it`, event
`twin-closed`); one that names an item still parked, or one that does not read, stays. Once the owner answers a waiting task (or its ask), it leaves the todo
until the task changes again (`task set`): the turn is the dispatcher's.

A role that has a recommendation need not wait for the owner: it takes it, carries on, and records a **decided** item
(`zmina todo decided`). It waits on nobody: it is the last group of the list, after everything that waits, newest first;
never overdue, never blocking, never counted as waiting, never pushed and never told to a plugin. One older than 7 days
is not listed, and the ticker's next beat (or a `todo decided` before it) closes it (state ignored, no closer; event `decided-expired` with the ids;
`zmina show` reads it as closed after a week, not reviewed). On the ui page it is a group of its own, "Decided, for your
review", last and newest first, in no count; each reads like a check (Done says Reviewed, Later, or an answer in words).
**Every zmina on a crew's files must be this build before `decide: on`:** an older one lists a decided item as an ordinary
open ask.

| Command | Does |
|---|---|
| `zmina todo add <text...> [--title "<few words>"] [--rec "<answer>" --reason "<why>"] [--option "<answer>"...] [--kind decision\|check] [--from <role>] [--task T-n] [--blocks <role>] [--decide] [--security] [--until HH:MM\|<span>] [--project <p>] [--about "<topic>"] [--again "<what changed>"]` | ask the owner; prints `A-3`. `--about` names the topic it settles, in a few words: a topic his word settled in the last 30 days is refused, exit 7, unless `--again` says what changed (see The owner's word, given once). `--until` is when you want it answered by (see Until). `--decide` makes it a decide (see Two classes): it reaches him at once and never lapses; without it, a look for his digest. `--security` marks a question about security (a secret in the open, a leak, access): a decide, listed first among them. With `--rec` (also `--recommend`) or `--option` it is a decision, else a check. `--option`, repeated (12 at most), offers answers to pick from, in a few words each: a plugin shows them as buttons, and the owner answers one with `todo answer A-3 "<its words>"`. **A role's question goes with its answers** (the owner's hand asks in any shape): a decision needs two `--option` at least, and `--rec`, when given, is one of them word for word; a check is something only he can do, and one whose words ask him something (a sentence ending in `?`) is refused: ask it as a decision. Each refusal writes nothing and says how to ask; the ask_budget is checked first. `--from` defaults to `$ZMINA_ROLE`; `--project` to the `--task`'s. The page shows the title, the text on expand. |
| `zmina todo decided <text...> --reason "<why>" [--instead "<what was not done>"] [--title "<few words>"] [--task T-n] [--project <p>] [--from <role>]` | record what you decided instead of waiting; prints `A-3`. `--reason` is required. Event `decided` in the log. A decided item is not edited, and `todo add --kind decided` is refused. |
| `zmina todo edit <id> [--title …] [--text …] [--rec …] [--option …] [--reason …] [--blocks …] [--project …] [--decide[=false]]` | change an open ask's words (`-` clears one; `--decide` makes it a decide, `--decide=false` a look; clearing `--rec` makes it a check unless it has options; `--option` repeated replaces the list, `--option -` clears it). |
| `zmina todo checked <id> --verdict holds\|wrong\|unknown --evidence "<source: what it says>"` | say what you found when you compared an open ask with its source (see Checked). Refused on your own ask and a closed one; on a decided item for every role but the crew's checker (`checker:` in the crew file), whose `holds` takes it off the owner's list (see The crew's checker). Event `checked` in the log. |
| `zmina todo [ls] [--full] [--json] [--all] [--to <lead>]` | bare `todo` is `todo ls`, the same output and exit code (`todo --help`, `help todo` and `todo help` show the help; a word that is no command of `todo` fails with the commands meant and prints no list). What waits, in that order (`security` in `--json`), one line each (its title when it has one; `pushed Mon 14:02` when it last went to the owner's phone), then the decided items; the parked list's count last. `--full`: the whole text, an ask's options (`options: 1) yes  2) no`), a decided item's `reason:` and `instead:`. `--json`: `{items, later, complete, problems}` (an item's `pushed` time, `options`, `reason` and `instead` too); `complete` is false when an ask, task or parked file, or a store, did not read, and `problems` names them: the list is then not all there is, and a reader that compares lists (a digest saying what closed) takes no closure from it. `--to <lead>`: that role's list, the questions its workers asked it (no waiting task, no parked count). |
| `zmina todo yes <id> [--rec-sum <sum>]` | take a decision's recommendation; on a decided item, it is fine (closed, nothing queued). `--rec-sum` is the sum of the recommendation the owner was shown (a plugin's `answer.yes` carries it): refused when the ask's recommendation is another now, edited since it was shown (`A-3: the recommendation changed since it was shown; it is now: …`), so a button sent before an edit never approves what replaced it. A plugin's yes (`--by`) without one is refused; a yes typed by hand or given on the page takes the ask as it is. A crew push ask (below) takes no plain yes. |
| `zmina todo add --action crew-push <node> [--task T-n] [--from <role>] [--project <p>]` | ask the owner to push this crew's file to one node of its `nodes:` (below); zmina reads both files and builds the ask itself, prints `A-3`. Any other words (`--rec`, `--option`, `--reason`, `--title`, `--kind`, `--blocks`, `--security`, `--decide`, `--until`, text after the node) are refused. It has no class: it never lapses. |
| `zmina todo yes <id> --by <plugin> --action-sum <sum>` | the owner's yes to a crew push ask, through a plugin the crew file allows it: runs that push, once (below). |
| `zmina todo done <id>` | a check (or a decision) is dealt with; a decided item is read and fine: closed, and the dispatcher hears nothing. `ignore` and `park` do the same (`park` still makes the `L-n`). That holds when the owner does it (terminal, page, a plugin); a role that closes one records what he said, and the dispatcher is told as for any ask. |
| `zmina todo answer <id> <text...> [--by <plugin>]` | answer an ask or a waiting task (`T-62`) in the owner's words; on a decided item it says what to redo, and the dispatcher hears `A-5 · redo: <words> — decided: <text>`. The first answer wins: an ask that is closed is refused (`A-3 is already answered`, exit 1), and a plugin's answer to a waiting task already answered or set aside is refused too, so a late tap on a phone never counts beside the keyboard's; at the keyboard a follow-up answer to a waiting task, or one after `ignore`, works as it always did. `--by` is a plugin answering in the owner's voice (see Plugins): the dispatcher's note says `(answered through plugin pager)`; `todo yes`, `done`, `park` and `ignore` take `--by` too. Run by a role (`$ZMINA_ROLE`), it records what the owner said in chat, and the dispatcher's note says so: `(the owner's answer in chat, recorded by <role>)`. `--from hand` and `--from ui` say the answer is the owner's own: taken only from the owner's hand as `crew push` asks it (a plain terminal; no `$ZMINA_ROLE`, and no Codex session any crew of the node could own), else refused, and a role records his words without `--from`, under its own name. With no `--from`, a Codex session zmina takes for the hand over the crew it works alone (a shared seat's tool of another crew pointing `--crew` here, or any Codex session while a crew of the node has a seat on the shared daemon or does not read) acts as `codex-thread` whatever `--from` says, and stderr says why: with no `--from` it is recorded as `codex-thread`, with `--from <role>` under that role, the note says `recorded by <it>`, a decided item it closes is no review, and the owner is not taken to be at the machine. The note goes to the dispatcher at once when it can take one, else with the beat. Run by the dispatcher itself (yes, done, park and ignore too), nothing is queued back to it — it prints `recorded`; the log line and a waiting task's answered mark stay. |
| `zmina keys <role> --choice <n> [--dialog <id>] [--by <plugin>]` (old name `choose <role> <n>`) | answer the question on a role's screen (a dialog with numbered choices, as `zmina ls --json` gives it) with choice n: the cursor moves there and Enter takes it, as Chat's `choose` does, and only while the session says it waits. `--dialog <id>` (`<role>:<fingerprint>`, or the fingerprint) refuses the press unless the question on the screen is still that one; a plugin must give it (see Plugins). Logged as `chose`. |
| `zmina todo park <id>` | put it on the parked list (an ask becomes `L-n`, "from A-3"); for a waiting task the dispatcher hears `T-62 · later`. |
| `zmina todo done L-3` / `todo park L-3` | a parked item its alarm brought back (`later add --until`): done closes it (the dispatcher hears `L-3 · done`); park puts it back on the list, off the todo, quietly. |
| `zmina todo ignore <id>` | set it aside for good: an ask closes with no parked entry; a waiting task only leaves the todo (until it changes), the task stays as it is. The dispatcher hears `A-3 · ignored`. |
| `zmina todo lift <id>` | a question addressed to you (a worker's, asked of its lead) goes on the owner's list: `to` cleared, the worker told; the addressee or the owner's own hand only (see A worker asks its lead). |

**The role that asked hears the answer too.** When the owner answers an ask (yes, done, answer, park or ignore; in a
terminal, on the ui page or through a plugin), and the ask's role (`--from`, else who ran `todo add`) is a role of the
crew other than the dispatcher, zmina queues that role the answer as well: one line, as `zmina send --when-idle --task` does
(delivered when it is idle, waits for its ack, its card about the ask's `--task`), from `zmina`: `[zmina] The owner
answered your A-3 («Which region?»): «us-east», in a terminal. It is recorded in the ledger (zmina log).` (a yes says
`yes, your recommendation «…»`, a park `parked for later as L-4`, an ignore `set aside`; the channel is `in a terminal`,
`on the page`, `through plugin pager`, or `said in chat and recorded by <role>`). The dispatcher's note then ends `; dev,
who asked, is told`, and the command prints `… · queued for the dispatcher; told dev` (`… · recorded; told dev` when the
dispatcher records it). That is when the asker is up; one that is not (as `zmina send` sees it: never started, released, put
down) is started for it when the crew file says `reconcile: assign`, the ask is about a task the asker holds and that task is
open or waiting, and the answer is the owner's own or the dispatcher's record of it (not another role's): it is started on the
task as `task new` starts a seat (its worktree, its conversation, its packet) and then told; the note ends `; dev, who asked, was
down: started on its task and told` and the command prints `…; dev was down: started it, told` (events `answer-started`, or
`answer-refused` with why when the start is refused: put down by hand, asleep, broken, holding other work). Otherwise it is not
told and nothing is queued for it: the note ends `; dev, who asked, is down: send it the answer`, the command prints `…; dev is
down: not told`, and the dispatcher's `zmina send` starts the seat. The answer changes no task. Nothing goes to the asker, and the note is as before, when the asker is the owner, the
dispatcher, the role recording the answer, a role the crew file no longer has, one placed on another node or moving
there, or a decided item (`todo decided`: the dispatcher acts on a redo). A queue too full to take the line leaves the
answer with the dispatcher alone (event `not-told`). A crew push's yes (`--action-sum`) and a lapse at `ask_shelf` tell no asker; one at its `until` does (see Until).

**Addressed to.** An ask's file may say whom it is addressed to: `to`, a role of the crew (a worker's question for its
lead). An ask with none, every ask written before it was kept among them, is the owner's and reads, shows and is written back
as before. `zmina show A-3` names the addressee in its first line (`decision for lead · …` in place of `decision for the
owner · …`); a decided item with one has a `to:` line; the page's item carries it as `to`.


**The owner's word, given once.** His word belongs to the organization: what he answered on the todo, and what a role
heard him decide in its own chat, are read on every node of it. A role that hears him decide something in its chat records
it at once: `zmina said "<his words, as he said them>" --about "<topic>" [--task T-n] [--from <role>]` prints `S-3`; the
record keeps the quote, the topic, the role, its session (`CLAUDE_CODE_SESSION_ID` or `CODEX_THREAD_ID`) and the time, one
file a record under `words/S-<n>.json` next to the crew file, never changed after (event `said`). Record only words he
said in your own chat, quoted as he said them: never a paraphrase, a guess, or what another role told you; a wrong record
turns that topic's questions away for 30 days. `--about` is required:
it is the key a later question is matched by. **Before you ask him, read his word:** `zmina said ls [--about "<topic>"]
[--json]` lists, newest first, the records and his answers of every member crew on each of its nodes, the far ones over
the owner's command line to their node, as `zmina <org> asks` reads them; a node or a crew that does not read is a line
under the list, never a warning on your stderr. An answer counts when he gave it himself (yes, done, an answer in words;
closed by `owner` or `plugin <name>`, or with no closer before closers were kept): not one a role closed, a lead's
answer or his words a role recorded with `todo answer` among them (record those with `zmina said`), not one zmina closed,
parked, set aside, lapsed, typed, or a role's decided item. `said ls --here --json` is this crew on this node only, what
another node asks (`{said, complete, problems}`). A `todo add --about "<topic>"` on a topic his word settled **at most 30
days ago** is **refused**: it writes nothing, exits 7, and tells the asker his word (`not asked: the owner already
answered it (A-1 about «lease» in acme-office on alpha, 2d ago, «…»): «done». His word on a topic holds for 30 days. …`).
Go on by it; if something changed since, ask with `--again "<what changed>"`: the question is asked, and `asked again:
<what changed>` goes into its reason for him to see. A question in nearly the same words as one he answered (case,
punctuation and spacing aside; 12 characters at least) is never refused: it is asked as usual, and you are told
`zmina: he answered a question like this on 2026-12-02: «…» (A-1 in acme-office on alpha)`. A `--decide`, `--security`
or typed (`--rule`) question is never checked; far nodes get 10 seconds, and one not read refuses nothing.

**Pushes.** With a `notify` command in the crew file the ticker pushes what waits on the owner, so it reaches his
phone without anyone remembering to (a crew whose plugin carries the same — reminders, what holds a role up and a role
waiting on its screen reach a plugin as events too — sets
`notify: off`, so nothing reaches him twice): each beat it reads the todo and sends what is due as one message
(`waits on you: A-3 log in on the box (blocks dev)`, several as `2 wait on you: …; …`). An item goes as its id with
the title it was given (an ask's `--title`, a task's `--title`), else with its kind (`A-7 decision`, `T-12 task`),
and the role it holds up: never its text, note or recommendation, which stay on the todo. `notify_on: blocking` (default, with `reminder` and `version`): an item that holds a role up (an ask with `--blocks`,
a task waiting on him while its role sits idle, a role that has waited on its screen 15 minutes: Plugins, A role that waits) the first time it does and again every `notify_again` (default 24h;
`off`: once) while it still does. `notify_on: ask`: every new ask, decision or check, once (not those open when
pushing began, not the check a reminder made: its text already went). Nothing is pushed in `quiet_hours` (the crew's
`timezone:`); what was due then goes on the first beat after, if it is still there. Reminders are not held: their time
is the one set. The command gets `$ZMINA_EVENT` (`blocking` when any item in the message blocks, else `ask`;
`reminder` for a reminder) and `$ZMINA_ALARM` (the item ids). The text is written by roles: a notify command passes
it on as data and never evaluates it (no `eval "$1"`). The log has `pushed`, a failure `notify-failed`: a send that
fails leaves its items due and is tried again 15 minutes later. The state keeps when each item went (`pushed`) until
it leaves the todo. Without `notify` doctor warns: nothing that waits
on the owner reaches his phone; `notify: off` says that is meant, and doctor then says it plainly (`ok`) instead.

Every role hears at boot, from zmina itself (`shift.AsksRule`): a question only the owner can answer goes on his list
with `zmina todo add`, not only into the chat (and is named by its A-n when asked in chat); when he answers in chat, the role
records it at once (`todo answer` / `yes` / `done`), so no question he answered stays open. A turn that ends on a bare
question in its last reply, with nothing of the role's on his list, is still told to the plugins after a while (see Plugins: a
turn's question), as a fallback: with no options and no recommendation, and not at once. And how a file reaches him in Talk
(`shift.FilesRule`, under Browser chat). And how to wait (`shift.WaitRule`): a long command or a wait for a condition
(a build, CI, a deploy, a file) goes in the background — Bash `run_in_background`, or Monitor with an until-loop — and
the turn ends; the role is woken once when it ends and looks once. Waiting for another role, it just ends its turn:
zmina brings it the line. No sleep loops, no repeated status checks: each is a turn that reads the whole conversation
again (`zmina usage` counts them as `WAITS`). A Codex role, whose runtime has no background command that wakes it,
hears `shift.CodexWaitRule`: wait inside one command (`until <check>; do sleep 30; done`) with that shell call's own
timeout set above the wait, never by calling a check again and again. A crew with `decide: on` adds `shift.DecideRule` for
every role, Claude or Codex, the dispatcher too: do not stop on a question you can answer yourself; take the recommendation,
carry on, record it with `todo decided`, and ask only what is critical (production, money, keys or access, deleting what
cannot be brought back, anything that leaves the crew, a choice with no recommendation). A role started before this hears it at its next
start. A role whose boot is empty (no `boot:`, no `AGENT.md`, not the dispatcher, no Codex seat in the crew) starts
with no prompt and hears none of these rules.

**The command sheet.** Every role but the dispatcher hears, at boot and after all its other rules, a command sheet
(`shift.CommandSheet`, at most 1,500 characters, Claude or Codex alike): the dozen commands a worker runs all day, one
working line each, so it does not read this reference to find them. They are `task show`; `task set <id> --note "<done> ·
left: <left>"` and `task set <id> waiting --on <who>`; `task checkpoint` and `task result` with `--file` (the sections of the
role's handoff shape: strings only, none more or less than the packet lists; the sheet names the default ones); `task done
--note`; `send <role> --when-idle --task`; `ack`; `ls`; `task ls`; `log`; `read`; `grep`; `todo ls`. What the other boot
rules (above) and the task packet already say is left off it. The dispatcher, who reads the reference, hears none, and
`doctor`'s `boot` line counts the sheet in the characters a role starts with. A test runs each line through the real command
tree, so a command or flag that is renamed fails the build instead of the sheet misleading every role.

**Entered from another crew.** A command run in a session of another crew (zmina starts every role with its crew file in
`$ZMINA_CREW`; here that is not the crew file the command works through `--crew`/`--config`) is marked with that session: `dispatcher of
crew default`, or `a session of crew default` with no `$ZMINA_ROLE`. An ask it adds keeps it (`entered`: `todo ls` adds
`· entered by dispatcher of crew default`, `zmina show A-3` an `entered by:` line); an answer or a close it makes says it
after who answered (`owner, entered by a session of crew default`, the `closed by:` line of `zmina show`; a task it
answers the same); every event it logs carries it (`zmina log`: `by hand (entered by dispatcher of crew default)`,
`--json`: `entered`). A tool of a seat on the shared Codex daemon has neither variable, only its thread (`$CODEX_THREAD_ID`),
and is told by it. The crew being worked is asked first: a thread that is the live one of its own seat is that seat
working its own crew, unmarked, whatever another crew's record says. Then every other crew of this node is asked, all
before any is named. Every seat counts on its own: a Codex seat on the shared daemon that is up and runs the thread as its
live conversation (a seat on its own process, one that is down or one whose conversation cannot be read is none). Exactly
one such seat marks it as that seat, `dev of crew default`; two or more, of one crew or of several, mark it as
`a seat of another crew, not told apart (dev of crew default or review of crew default)`, never one of them as if sure. The
look writes nothing of the other crews (their crew file and state are only read: no crew-file history, no event, no lock),
and a crew whose file or state does not read claims nothing. The owner's own terminal (no `$ZMINA_CREW`, and a Codex
thread no crew's seat on the shared daemon runs) and a session of the crew itself enter as they always did, so the
owner's own answer and one an agent entered for the owner are told apart. The mark says where a command ran, not that the
owner said it; who acts is unchanged, but for the owner's own answer on the todo: a Codex session any crew of the node could
own answers as `codex-thread` (`role codex-thread, entered by dev of crew default`), never as the owner.

### zmina's own items (housekeeping)

zmina's own housekeeping does not go to the dispatcher, whose model would decide the same thing again and again: it goes here, as
**items from zmina** (role `zmina`, by `zmina housekeeping`, a check that never lapses), each with the plain command that fixes it
(`To fix it, run: …`), or zmina fixes it itself.

- **One open item for each condition.** The item's words are updated while the same thing lasts (a count that grows, a date), never
  repeated; one the owner closes is not made again while the condition lasts; zmina closes it itself, with `zmina closed it` in its
  answer and no closer, when the condition clears (event `housekeeping-closed`), and a condition that comes back is a new item.
  A check that could not be made (a git or a claude that did not answer, an address book or a todo that did not read) opens and
  closes nothing: only a definite answer changes an item, so one does not flap between beats.
- **One item for a machine, not one for each crew.** Every crew of a machine runs the same beat, so what they all see is held by one
  crew at a time, the first whose beat asks (`~/.zmina/claims.json`, renewed at each beat; a crew silent for 10 minutes loses it to
  the next that asks). A duty is the node's mesh certificates, a clone the crews' files lie in (its behind, no-branch and
  no-upstream items), a settings folder (its own duty, so a crew's folder is never held back by another crew's clone), or a Claude
  login of one namespace. Only the crew that holds it puts the item on its todo; another that held it before closes the one it had.
  The crew that takes a duty over closes what the last holder left open in the todo of the other crews of the machine (a crew whose
  state is locked that moment is not waited for: its own beat closes it), and does not make an item again that the owner closed
  while the condition lasts (that is kept in `claims.json` for the condition, and forgotten when it clears).
- **What goes here.** The crew file's clone behind its remote branch that zmina could not move, on no branch or following none, and a
  folder of settings with files not committed (Crew file, Source); a hook of an older zmina in a role's session, with
  `zmina restart <role> --continue` (a session that was not told its start's tag stays a dispatcher note: its lines are held now); a
  Claude login of the crew's namespace that is gone or expires within 7 days, with `CLAUDE_CONFIG_DIR=<namespace> claude` and `/login`
  (asked of `claude auth status` at most every 6 hours, in a crew with a Claude role, by the ticker of the node that runs the crew;
  every 15 minutes while its item is open, so that it closes soon after the owner has logged in; gone, or out within 2 days, the
  item is a decide (`check!`): the week before it only stands on the todo, then it reaches the owner at once and is told again a
  day on, as a crew whose login ran out does nothing until he logs in);
  a mesh certificate of this node, or on the owner's node a peer's, that has run out or runs out within 30 days, with
  `zmina node renew <n>` (Nodes).
- **What zmina fixes by itself.** A clone behind its remote branch with a clean working tree, nothing of its own and git at rest is
  fast-forwarded with `git merge --ff-only --no-overwrite-ignore` and logged (`source-ff`). Never a push, a reset, a tree with a
  change in it or an ignored file of the clone's own (a file the remote branch starts to track stays the owner's to move). A clone
  is put on the todo as behind only when zmina refused for a reason that lasts (a change in the tree, commits of its own, git half
  way through something, a file in the way); a git that failed or timed out, or a clone another beat pulled meanwhile, raises nothing.
- **What stays the dispatcher's.** Why no role starts from the crew file (it is not committed), and commits not pushed, in the words
  `crew file: the clone … has N commits not pushed to origin/main: other nodes do not have them`, source `zmina`, which a crew's
  standing order can match (`when: {from: zmina, has: "not pushed to origin"}`). The dispatcher never changes the crew file: its steps
  (`tell`, `restart`, `reassign`, `task`, `owner`, `none`) run only commands that move work and words (`internal/pass`, pinned by a test).

### Ask budget

The crew's `ask_budget: <n>` is how many questions each role may put to the owner in 7 days, counted
back from now; a role's own `ask_budget: <n>|off` overrides it, and the dispatcher, where a role past its budget takes its
question, is limited only by its own. Default off: nothing is counted against anything. What a role puts on the owner's
list itself with `todo add` is marked in its file (`"budgeted": true`) and spends one, its instances' with it, whatever
becomes of it. It is the budget of the role whose session asks, whatever role `--from` names. One closed unanswered (lapsed
at `ask_shelf`, or past its `until`) is spent for nothing, and is named so for 7 days from its lapse. A `todo decided` item, a worker's question to its lead (lifted later or not), a typed ask (`--rule`, `--action`),
the owner's hand's and one entered from another crew
spend nothing; nor does an ask from before the budget. The last one left is said (`zmina: the last of dev's 8 questions to
the owner in 7 days (ask_budget)`). Past it a look is refused, nothing written, exit 1: `dev has put 8 questions to the owner
in 7 days (2 of its questions lapsed unanswered), its ask_budget is 8: decide it yourself and record it (zmina todo decided …), or take
it to the dispatcher (zmina send dispatcher --when-idle …); a question only the owner may settle, now, goes with --decide`,
event `ask-over-budget`. A decide (`--decide`, `--security`) always goes, spends one, and says it is past the budget.

### A worker asks its lead

`todo add` by a worker (a role with `lead:`, or a copy of it) writes `to: <lead>`: the question
is on the lead's list, not the owner's. It is on none of his views (`todo ls`, the page, pushes, plugins, the digest,
doctor's count of old asks); `zmina todo ls --to <lead>` lists it, and a lead that runs `todo ls` is told how many wait on
it (`research-lead: 1 of your workers' questions wait on you: …`). The id alone is printed, as before; stderr says where it
went. A lead that is up is given a line that waits for its ack: `[zmina] researcher asks you A-3 «…» · recommended: «…»:
answer it with zmina todo yes|done|answer A-3, or lift it to the owner with zmina todo lift A-3 …`; one that is not up is
named to the dispatcher (`researcher's question A-3 waits on its lead research-lead, which is not up: send it the
question …`), whose send starts it. The lead answers it with `todo yes|done|answer|ignore`: closed by `role <lead>`, the
worker told `[zmina] Your lead research-lead answered your A-3 («…»): …` (when it is up; when not, the lead's output says
so and the lead sends it), the dispatcher told nothing. `todo park` is refused: the parked list is the owner's, the lead
lifts instead. `zmina todo lift A-3` (the lead, or the owner's own hand) puts it on the owner's list: `to` is cleared, a
look's shelf starts again from the lift, the worker is told when up, and from there it is any ask of his (his answer goes to
the worker). Any other role's answer or lift of it is refused naming the lead; the owner may answer it on his own without a
lift. `--security` skips the lead: the question is the owner's at once, a decide as always, and the lead (when up) is told
of it. A lead placed on another node is asked over the mesh (A lead on another node, under Tasks); one moving is not asked:
the question is the owner's, as before leads. A role without a lead asks the owner. The lapse at `ask_shelf` and the pass at `until` apply
to a lead's question as to any ask; the dispatcher's note names whose it was (`… (researcher's question to its lead
research-lead, which left it unanswered)`), and one with no recommendation stays open for the lead. `todo decided` is not routed: a worker's decided item is the owner's to read.

### A crew push asked of the owner

A crew push changes what another node runs, signed with `owner.key`, so it is the owner's: `zmina crew push` refuses a role.
The owner can also say yes to one on his phone, bound to what he was shown:

1. **The ask.** A role (or the owner) runs `zmina todo add --action crew-push <node>`, nothing more. zmina, on the owner's node
   only, checks what `crew push` checks (a node of `nodes:` that is not this one and said `crew_sync`, a file within the cap that
   loads for every node), reads the file the node holds (as `crew pull` does: nothing is written there) and keeps in the ask, as
   its `action`: the node, the crew, the sum of this node's file (`source`), the sum and the content of the file there
   (`target`), the diff between them (made plain), and `sum`, the SHA-256 that binds the ask's id, the crew, the node, both sums
   and the diff. No ask is made for a node that holds this file already, has no such crew (an ask never makes one: no
   `--create`), or sent a file that is not the one it names. `todo edit` refuses it. The ask is a decision with no recommendation: no yes on the page or
   in a terminal (`todo yes A-3` is refused, `crew push <node>` is the terminal's way); `todo answer`, `done`, `park` and `ignore`
   close it, and push nothing. `todo ls` shows `crew push <crew> to <node>: <target> there replaced by <source>`, `--full` the diff.
2. **The card.** A plugin whose `actions:` in the crew file names `crew-push` is told the ask with its `diff` whole and
   `answer.yes` = `["zmina","--crew","<file>","todo","yes","--by","<plugin>","--action-sum","<sum>","--","A-3"]`; its title and
   text are the action's (`crew push <crew> to <node>`), never words a role wrote on the ask. Only a whole diff goes to a card: diffed line by line (not
   the note that the two files are too different to show so), both files valid UTF-8 with no character that making it plain
   would drop, no session tag, at most 2000 characters (the ask's `action.whole`). Any other goes to no card: `needs_terminal`,
   no `diff`, no yes; the owner pushes in a terminal. The cockpit's card of the ask offers no Yes. Any other plugin gets the same, without the diff and the yes.
3. **The yes** is taken only from a plugin's own run (`--by`, `ZMINA_PLUGIN`, no role, and no Codex session any crew of the node could own, whichever crew `--crew` names: the owner's hand as `crew push` asks it) whose `actions:`
   names `crew-push`, on an open ask whose diff goes whole to a card, with the `--action-sum` of that ask: a sum of another ask or
   another diff (an ask rewritten after the card went out) is refused, and the ask stays open. A yes that passes is spent,
   whatever comes of it: zmina checks every field of the ask against the files (this node's file must have the `source` sum, the
   kept file the `target` sum, the diff must be the one of the two: an ask whose fields a role rewrote does not hold together),
   closes the ask as yes, and outside the state lock sends this node's file **once**, at once, to that node only, based on the
   `target` sum: an edit there since the ask makes the node refuse it, and nothing is written. The file there may differ from the
   one last sent (an edit made there): the diff showed what it loses.
4. **The result** is `pushed …` (as `crew push` says it, and recorded as the file held there), `refused: drift: …` (this node's
   file or the node's changed since the ask; the diff as it would go now is printed for the owner), or `failed: …`; it is the
   ask's answer and `action.result`, and the `answered` event's `text`. While the push runs (`pushing`, up to 90s) no plugin is
   told the ask ended. A second yes, or any later answer, is refused: the ask took its first one.
5. **The trail.** Event `crew-push` in the log for the ask (`A-3 asked: <crew> to <node>, source, target, action`), for the yes
   (`A-3 yes, owner via plugin <name>: …`), for a refused sum, and for the result; the node keeps what it replaced in its crew
   file's history (by `mesh <owner node>`, how `crew push`); the dispatcher hears `A-3 · yes: crew push <node>: <result>
   (answered through plugin <name>)`, and on a refusal how to ask again (`zmina todo add --action crew-push <node>`).

Never through an ask: another node or crew than the one it names, `--create`, a move, a retire, `crew pull --write`,
`node enroll`, all nodes at once, or a second try on an old yes. `--action-sum` is no flag of `crew push`: the push a yes runs
is zmina's own, from the ask. Nothing of this is in `state.json`.

Every answer — from these commands or the ui page — closes the ask (a waiting task keeps its state) and queues a
note for the dispatcher like `zmina send dispatcher --when-idle --signal`: `hand: A-3 · yes: <rec> — <text>`, `ui: T-62 · <words>`,
`ui: A-4 · later (L-5) — <text>`. **The dispatcher acts on it**: does what was decided, hands the answer to the
role that asked, moves a waiting task on; for a decided item that is `ui: A-5 · redo: <words> — decided: <text>`: it
has the role redo it. Event `answered` in the log (the owner's done, yes, ignore and park on a decided item log it and queue nothing).

### Typed asks in shadow

`zmina todo add --rule accept --task T-n [<text>]` asks whether T-n's reviewed work goes into local main as a typed
question: a decision (words and the recommendation `merge it into local main` are zmina's when none are given), routed
as any ask (the owner, or the asker's lead). `zmina todo decided --rule accept --task T-n --reason "<why>"` records that
a role took it itself (`decide: on`). The task must exist; priority is refused (crew-sync, seat: below),
and so is `--rule accept` with `--action`. With the kind off in the crew file's `rules:` (the default) the ask is an ordinary one and no rule runs (zmina
says so); `on`: Rules, A kind on.

The ticker gathers the facts itself, never from the role's words: a pass, `zmina _rules`, spawned when the crew file
sets a kind and a typed ask has no verdict yet, one at a time (`rules.lock`). An ask whose kind the crew file sets off
is no work of a pass: nothing is gathered for it, no checker, gate or peer read runs, no verdict is kept, and it waits for
its answer as any ask; the pass reads the crew file again just before it gathers each ask, so a kind set off (or a crew
stopped or retired) after the pass began gathers nothing either. It reads the task, its last review,
`auto_review`'s rounds, who set its criteria and check, the check that closed it, the author's open decided items on it,
the head of its worktree, then builds the merge loop's gate merge of that head with main (in the gate's worktree, as in the loop) and runs
the crew's own `done_check` there, as closing a task runs it (in the machine's test turn when it asks for one): where the
crew sends its checks, never a `make verify` of the machine that runs the crew. A crew with no `done_check` has no check
a rule may trust: the merge is still built for its diff, and the `verify` fact fails (`no done_check in the crew file`).
`ledger`, the first fact: every task and ask file read; one that does not load (it may be the task, a later review or a
decided item of the author) is named, no gate runs: owner. In `on` the take reads the ledger again under the lock and takes
nothing on one that does not load (`rule-not-taken`, `the ledger does not all read`).
In `on` the take also wants the `done_check` the owner's on stood on: one put in or changed since the newest version his hand
wrote accept's mode in takes nothing (`rule-not-taken`, `done_check changed since the owner's hand set accept on`), the ask
waits for him; `zmina rules set accept on` again takes it. The gate keeps the check it ran: one other than his (the file changed
before the pass and put back while it ran) takes nothing (`the gate ran a done_check other than the one the owner's hand set
accept on with`). The gate's check runs with `GIT_NO_REPLACE_OBJECTS=1`, so a git it runs reads what the rule's git reads.
Then it reads the merge's diff (the headings of each Markdown section it touches). The author's side is the seat the task
is given to and, when another closed it as done (its lead), that one too; the review counts only from the seat that
closed it with its verdict, that seat the review's own (its assignee), bound to its hand-out, and none of the author's
side (`reviewer` fails `dev, the review is designer's`, `designer, closed on its name alone`). The diff touches no
stored format and nothing of the rules: the rules engine and what it stands on (`internal/rule/`, `internal/cli/ruling/rules_*`, `internal/cli/ruling/criteria*`, `internal/cli/ruling/area.go`, `internal/cli/rules.go`,
`internal/cli/shifting/priority.go`, `internal/cli/running/action.go`, `internal/cli/tasking/loop.go`,
`internal/crew/rules.go`, `history.go`, `rank.go`, `internal/asks/rule.go`, `internal/cli/actor.go`, `internal/cli/crewing/crew_history.go`,
`internal/cli/crew_history.go`, `internal/cli/asking/todo_action.go`, `internal/cli/ops/crewpush/`, `internal/cli/ops/verdict/`, where it hooks into answers and the ledger: `internal/cli/asking/todo.go`, `internal/cli/ask_store.go`, `internal/cli/asking/todo_lead.go`, `internal/asks/`,
`internal/ledger/`; what writes a batch's facts and where a crew file comes in, `internal/cli/tasking/task_land.go`, `internal/cli/tasking/review_branch.go`, `internal/taskproof/binding.go`,
`internal/worktree/land.go`, `internal/cli/crewing/crew_pull.go`, `internal/cli/crewing/crew_push.go`, `internal/cli/crew_sync.go`, `internal/crew/put.go`, `edit.go`; the criteria store and its checker, `internal/loop/`, `internal/cli/working/loop.go`, `internal/cli/ops/itemview/after_merge.go`, `internal/loophost/`, `internal/donecheck/`, the
`Makefile`, `tools/`, `.golangci.yml`), the `rules:` key, the Rules section of this reference. The accept rule says yes
or owner, with each fact's want and got; it is kept on the ask (`rule`), event `rule` (no verdict in it).

**What a batch is made of.** Work that reaches main as a batch (an integration branch such as `next`, many tasks merged into
it, main takes it whole) is kept in three optional fields, and a file without them reads, and is written back, as before (an older zmina drops
them from a file it rewrites). A task keeps `landed: {into, commit, prev, at}`, its work put into the branch `into` by `zmina
task land` (Tasks): the commit the branch was set to and the one it pointed at before. The review field is written by `zmina
task new --kind review --branch` (Review); the ask fields by `zmina todo decided --rule accept --branch` (A batch, below).
These records, never a note or a commit message, say which tasks a batch holds. A review of a whole branch keeps
`review: {branch, head, round, verdict}`, with `head` the branch's head when it was filed and no `of`; it is a review of that
head only, and a branch that moved before its close is a head it does not count for. A typed ask keeps `rule.branch` and `rule.head` when it is about a branch, and `rule.base`, the commit the work
goes onto: all three read by zmina when the ask is made, never taken from the role's words. Its `rule.snapshot` (`landed`, each
member with its landing's `commit` and `prev`, `reviews`, `landings`, `repo`) is what the branch held when filed: `todo decided --branch` reads it under the state lock from the
ledger and git (members, reviews within base..head, landings under way, the repository); when a task or ask file does not
read it stores none and says `nothing stored: the rule will say owner`. The pass judges what it stored (below).

**A batch.** `zmina todo decided --rule accept --branch <branch> [--repo <dir>] --title "..." --reason "<why>"` records
that the lander takes an integration branch into local main: one item about the branch, no task (`--task` with `--branch`
is refused, so is `--branch` without `--rule accept` or with no plain branch name; no words: `Took <branch> into local main`). zmina reads the branch's
head and `main` in the repository (`--repo`, else the current directory's) when it is filed; file it before the merge.
The pass gathers on those two commits only, never the checkout or main as they are by then, in the repository the item stored
(the one it was filed from), never one found now; the rules' git runs with `--no-replace-objects` (`GIT_NO_REPLACE_OBJECTS=1`),
so a replace ref changes nothing they read. Only tasks of that repository are read (one naming none counts as of it): a branch of
the same name elsewhere, its reviews and landings, is not. `repo`: that repository opens and holds both commits, else it is named
(the one fact for it: `since filing` is then left out), and no member's task names another one (`T-1 of <dir>`): owner. `ledger`: every task and ask file read; one that does not load (it may be a member, its author
or a review) is named and nothing more is gathered: owner. `since filing`: members (landed at a commit in base..head: an earlier
batch's landing is not stored), landings and reviews are the ones the item stored, and the ledger read again now must give the same (a member reopened, given to another seat and closed again, criteria or a
check set anew or replaced by the same setter, a review come or gone): the first field that moved is named (`T-1 criteria
changed`), owner; an item that stored none, or a member's criteria and check as presence only (`T-1 criteria/check not stored
at filing`, filed by an older build), is owner too. `landings`: no landing under way (moved, not recorded) into
the branch at a commit in base..head, nor one whose commit is no full id of a commit in that repository (short, empty,
absent: `T-1 commit … not read`); one is named, owner, and the lander answers the item by hand: zmina never records a landing after its branch went on. `members`: tasks whose `landed` names the branch at a commit in base..head, at least one;
`covered`: every commit there reached by a member's landing (one put in by hand is not: owner), and each landing made on the base or on another member's landing, as its stored `prev` says (one made on a commit put in by hand between landings reaches it, and is named: `T-2 made on 1234567890ab`; a member stored with no `prev`, by an older build, too): owner; `task state`: all done;
`author side`: every member's seat and closer, a copy counting as its role, each also as the role it stands for now (`was:`); `review`: the branch's last review within
base..head passed exactly the head, and no other review of that head is a reject, open or unfinished (two seats on one
head: the later accept does not outvote the reject); `reviewer`: its own seat, bound, none of the author side, as stored or as its role now; `review rounds`: the
branch's reviews within base..head within `auto_review`'s; no member's criteria or check set by the author side; no decided
item of the author side open on a member (typed accept items aside); one gate run of the head onto the base with the
crew's `done_check` (`merge with main`, `verify`; it stands for the check at the head too); its diff as a task's. Never
taken: a batch goes into main by its lander's merge, never by the rule. Compared as a task's take, but never hidden: the
item stays on the owner's list whatever the verdict; the look on a disagreement reads `Look: next (3 tasks) into local main?`. `zmina rules wait A-n [--timeout 2h]` blocks until the pass
gathered A-n (either form) and prints `A-n: the rule's pass is done`, never the verdict; no pass in time exits 124, an
item with no rule or of a kind set off fails at once. The lander's order: the branch review passes at the head, file the
item, `rules wait`, then `git merge --ff-only <head>` into main.

**Base kept.** Both forms keep `rule.base`, main when filed (a task's: of its repository), and the gate merges onto it: a
pass after the merge still sees the work's own diff. A merge that brings nothing (filed after the merge) fails `merge with
main` (`nothing to merge`): an empty diff never says yes. An older ask with no base reads main at its pass, as before, and
so does an open task-form ask the rule would take (on): its gate and check run on the merge the take makes, onto main as
another landing left it.

**crew-sync.** `zmina todo add --rule crew-sync --action crew-push <node>` is the crew push ask (A crew push asked of
the owner) with the crew-sync rule on it: the ask, its card and the owner's yes through a plugin are as without it; in
shadow only that yes pushes. crew-sync goes with `--action` alone (`todo decided --rule crew-sync` is refused: a push is the
owner's). The pass reads the ask's two files itself, this node's and the node's file the ask kept, each loaded as that
node reads it (the one sent on it and on every node it lists, as a push checks), and asks the node for the sum of its
file now (as `crew pull` does: nothing is written there; once a yes pushed, the ask's target is taken). Yes only when the
ask is not marked `--decide` or `--security`; both files load; every role the node runs now, the dispatcher too, is
still in the file, placed on that node, with no fewer instances; `nodes:`, `home:`, `org:`, `owner:` and `rules:` are as
they were (comments and layout aside); no other key is set, taken away or changed but the harmless ones (`other keys`,
each by its path: `roles.qa.model`, `done_check`); and neither file changed since the ask. Harmless for a role: `about`,
`place`, `instances`, `session`, `resume`, `expires`, `delivery`, `output_cap`, `context_max`, `context_action`,
`restart_at`, `restart_idle`, `restart_done`, `release_idle_minutes`, `batch`; for the crew: when it nudges and restarts a role, how
lines reach the roles, how the owner's questions are worded (`stuck_minutes`, `idle_minutes`, `release_idle_minutes`,
`renotify`, `morning`, `delivery`, `delivery_mid_turn`, `info_lines`, `doorbell`, `crossing`, `boot_grace`, `context_max`,
`context_action`, `restart_at`, `restart_idle`, `restart_done`, `owner_lang`, `output_cap`). Every other key (a model,
`service_tier`, `budget`, `limits`, a kit, hooks, `remote_control`, `done_check`, `watch`, routes, plugins, a role's `lead`
and `was`, which change who may close its tasks and whose records are its own, a key that changes when the owner is reached
or when his question lapses: `notify_on`, `quiet_hours`, `notify_again`, `ask_shelf`, `timezone`, `day_start`, a key zmina
gained after this rule) is the owner's: the files' words are
compared, not the crew zmina makes of them. A role added with harmless keys only, or one placed on another node changed,
takes nothing from the node. A crew push is always the owner's own ask: his answer is the baseline, and no look
is added.

The verdict is hidden while the ask is open: `todo ls`, `--json`, plugins, the page, `zmina show` and the log leave it
out. It is compared with the answer of whoever decides today: the owner's answer, a lead's, or a decided item (the role
took it; the owner's redo replaces that): `agree`, `false-yes` (rule yes, the answer otherwise) or `missed` (rule owner,
the answer took it); only a yes takes it, an answer in words does not. The ask keeps it (`rule.agreed`), event
`rule-shadow`, and `zmina show` then says `rule: accept v1: yes · agree`. When a role or a lead decided and the rule did
not agree, the owner gets exactly one look (`Look: T-n into local main?`, event `rule-look`), the verdict hidden on it
too; his answer to it becomes that item's baseline. An agreement adds none. A typed ask whose kind is set back to off
before the pass is left with no verdict.

A role's take on a task recorded with `todo decided --rule accept` is off the owner's list (`todo ls`, `--json`, the page,
plugins, pushes) while accept is not off and the rule agreed with it or has not judged it yet: he sees only
disagreements, the take beside its look. With no verdict a day after it was recorded (the pass could not run) it shows
as any decided item, for the rest of its week; so does every take once accept is off. `todo ls --all` shows the hidden
ones; `zmina show A-n` and his redo (`todo answer A-n`) work as before. Other kinds, a rule's own take and asks: as before. How each kind did in shadow: `zmina rules report` (Rules).

### The seat rule

`zmina todo add --rule seat --task T-n` asks for one more instance of T-n's role (it must have `instances:`), for T-n
queued at a busy one (default recommendation `add one instance of <role>`); `todo decided --rule seat` records that a
role added one. It runs in shadow as accept does: hidden verdict, comparison, one look per disagreement (`Look: one
more <role> for T-n?`). In shadow `instances:` is not changed (on: Rules).

The facts, each read by zmina: no `--decide`/`--security` mark; the role has `instances:`; a task queued 30m or more at
a busy instance (open, held behind the one its session works; waited since its creation, last reopen or hand-out to that instance, the latest); one more
within `rules.seat.max` and 9. Memory on Linux: MemAvailable less the median resident memory of the crew's live seats
(each seat's process and all under it, `/proc`) at least 2 GiB and three times that median, and full memory pressure
avg10 under 1%; on macOS (no per-seat figure): pressure level normal and no `start-held` in the log for 24h; any other
host fails. The role's plan under its pace line (a stale reading fails) and every window of it read fresh and under the
checkpoint share. A figure the host does not give never holds.

