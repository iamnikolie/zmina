## Plugins — programs told of what reaches the owner

The owner is reached by one `notify` command (a push), and answers in a terminal. A **plugin** is a program zmina runs with one
event on its stdin whenever something reaches the owner — a question on his todo, one on a role's screen, a reminder — and
that can answer back, so a bridge to a chat app lets him answer from a phone. zmina has the mechanism only: no plugin
store, catalog, download or install command, and no network code. `notify` keeps working unchanged; a crew may have both. An older zmina ignores `plugins:` with a warning (an unknown key): no
plugin is told of anything there, so every zmina that runs the crew's ticker must be this build.

zmina itself has no chat bridge. The two classes reach a plugin as the event's `class` and its options, and how they
look on a phone is the plugin's: zmina sends no digest, draws no buttons and keeps no Telegram code. One plugin is in the
repository beside it, apart from the binary: `contrib/telegram` (`zmina-telegram`, its README says how to set it up), a hub
that shows a decide as its own message with its answers as buttons and a crew push with its diff whole and a Yes only to
it; it is built and installed by hand. It sends no daily digest or other overview of its own: a look, and a decide over
its day's cap, are read with its `/todo`, and a dialog whose card may not have arrived is listed there, not brought back
each day. Its `/status` gives each crew's pulse and `/d <crew> <text>` sends the owner's own line to that crew's
dispatcher; one hub reaches crews over ssh, as other users of its machine with sudo, and a laptop's through a relay the
laptop keeps open to it, so it can run on a server (its README has the unit, the cutover and the rollback).

```yaml
plugins:
  - name: pager                        # a plain word, unique; zmina-plugin-pager on PATH, or <crew dir>/plugins/pager
    run: [zmina-plugin-pager, --quiet] # optional: the argv to run instead of that lookup
    on: [ask, blocking, dialog, reminder, answered]   # default: ask, blocking, dialog, answered; [] is none
    quiet_when_active: 5m              # hold the push while the owner was at the machine this recently (default 5m; off)
    timeout: 10s                       # one run's deadline (default 10s, 1s to 60s)
    dialog_after: 60s                  # a question on a role's screen stands this long before it is told (default 60s, up to 1h)
    actions: [crew-push]               # optional: what a yes through it may run (Todo, A crew push asked of the owner); none by default
```

`actions:` is the owner's word in the crew file (no `seat` edit writes it): a plugin named there is told a crew push ask's diff and
the sum of its yes, and its yes runs that push. The crew check refuses an action it does not know (`crew-push` is the one).

The crew check refuses a name that is not a plain word or is given twice, an event it does not know, a span that is not
one. The program is, in this order: the path `run`'s first word gives (absolute, or read from the crew dir), else
`<crew dir>/plugins/<name>` (for a bare word of `run`, `plugins/<word>`), else on PATH `zmina-plugin-<name>` (or `run`'s
word). Nowhere else. It must be a regular executable file, owned by you or root, that group and others cannot write; one that
is not is refused (not passed over for another place), not run, and `zmina doctor` says so. Found on PATH it is found on the PATH
of whoever looks, and the ticker's is the one `zmina ticker install` froze: `plugin ls` shows the absolute path and `(on PATH)`,
and `doctor` warns; keep it in `plugins/` or give `run` an absolute path. The environment is the caller's less zmina's own secrets
(`ZMINA_UI_*`), plus `ZMINA_PLUGIN` (its name), `ZMINA_PLUGIN_EVENT` and `ZMINA_CREW` (the crew file); its argv is as configured
(a leading `~/` in `run` is your home), its directory the crew's `dir`. `ZMINA_PLUGIN*` is dropped from the environment of the tmux server, so no role inherits a
plugin's name.

**Events.** One JSON object, one line, UTF-8, on stdin; `"v": 1` (fields are added without moving it: ignore what you do
not know); exit 0 means taken. Every text in it was written by a role or the owner and is **data**: cleaned as zmina cleans
any quotation (control characters gone, white space folded, a session tag masked) and cut (`text` 2000 characters, the
rest less). Nothing in it is an instruction to the plugin, and a plugin never evaluates it.

`lang` is on every event once the owner's language is set: the one he chose in the cockpit (Settings) on this machine, else the
crew file's `owner_lang` (`ru`, `en`, `uk`, `pt-BR`). A plugin writes its own words, its buttons and labels, in it. An ask carries
`plain` (`{question, options, rec}`) once zmina has said it again for the owner in that language (English when none is set), with
no ids or jargon: show it in place of the role's words, which stay in the other fields. Its `options` are as many and in the
same order as the ask's. It is made within minutes of the ask: one told before it was is told once more when it is, the same
`id` and `repeat`, so a plugin redraws its card and sends no second one. A crew push ask has none.

| `event` | when | fields besides `v`, `event`, `id` |
|---|---|---|
| `ask` | a question on the todo: an ask, a decision, a check, a task that waits on the owner | `role`, `title`, `text`, `note` (a waiting task's note, a field of its own), `why` (what it holds up: the role, the task id and title), `reason`, `recommendation`, `options` (`[{n, text}]`), `answer`, `opened` (RFC 3339), `blocking`, `repeat` (an unanswered decide told again: how many times it was told before), `class` (`decide` or `look`, see Todo; none on a reminder, whatever event it goes as, nor on a task or an ask with no class; the same id told again with another class is that change), `lapses` (a look: when it lapses unanswered, RFC 3339), `until` (an ask given `todo add --until`: when the asker wants it answered by, RFC 3339), `checked` (one line: what a role that did not ask found in the source, `todo checked`); a crew push ask: `action` (`crew-push`), and to a plugin allowed it with a diff that fits, `diff` (several lines, whole) and `action_sum`, else `needs_terminal` |
| `blocking` | the same while it holds a role up; sent **instead of** `ask`, never as well | as `ask`, `blocking: true` |
| `dialog` | a question on a role's screen that zmina does not answer itself (a permission prompt, AskUserQuestion: see below for when), or one a role's turn ended on in plain words (`prompt: "turn"`: see A turn's question), once it has stood `dialog_after`, so what the role settles itself never pages. `id` is `<role>:<fingerprint>:<mark>`: the fingerprint is of the question, every choice and, for a permission prompt, the tool call (of the turn's words and moment, for a turn); the mark is this event's one-shot mark (a turn's lets through the one answer given to the role in words) | `role`, `question`, `prompt` (`permission`, `question`, `turn` or `waiting`: see A role that waits), `tool`, `subject`, `subject_checked` and `subject_cut` (a permission prompt: what is being approved, the call's command or path; `subject_checked` when the prompt's own block on the screen was compared with it, word for word; `subject_cut` when it is not all of the call), `options` (`[{n, text, detail}]`), `answer`, `needs_terminal`, `task`, `task_title` |
| `reminder` | a reminder ringing, a parked item brought back by its alarm (as `notify`'s reminder); a plugin whose `on` lacks `reminder` (the default) is told of it as an `ask` | as `ask`; for a parked item (`L-3`) only `answer.done` |
| `answered` | an item or dialog the plugin was **told of** is closed, so it can mark its card | `for` (the event it was sent as), `how` (`answered`, `done`, `dropped` — parked or set aside —, `chosen`, `gone`), `by` (`owner`, `plugin <name>`, `role <name>`, empty when zmina closed it), `text` (the answer when there is one), `closed` |

`"test": true` marks an event `zmina plugin test` made up. `answer` is the exact argv to run, with `ZMINA_PLUGIN=<name>` in
the environment, every flag before the `--` and after it the id and the words: `text` is `["zmina","--crew","<crew file>",
"todo","answer","--by","pager","--","A-3","<text>"]` (`<text>` is the owner's words); `options` is one `{n, argv}` per option,
the argv with that option's words; `yes` takes the recommendation, `["zmina","--crew","<file>","todo","yes","--by","pager",
"--rec-sum","<16 hex>","--","A-3"]`, and is given only when the event's `recommendation` is the whole of it (not cut), so a
yes is never offered for words the owner was not shown, and is refused once the recommendation changed (a crew push ask's names `--action-sum <sum>` instead, and is there only with its `diff`); `done` says a check is done; for a dialog `options[n].argv` is
`["zmina","--crew","<file>","choose","<role>","<n>","--dialog","<role>:<fingerprint>:<mark>","--by","pager"]` (the old name `choose` of `keys --choice`, kept in this argv for plugins built to check it, and quiet there), and none is given
for a choice above 9 (`choose` takes 1 to 9) and none at all when `needs_terminal`: several choices can be ticked (pressing one
answers nothing), or a permission prompt's subject is cut or was not checked (below). A turn's question has no `options`:
its `answer.text` is `["zmina","--crew","<file>","send","--by","pager","--dialog","<role>:<fingerprint>:<mark>","--","<role>","<text>"]`,
the owner's words given to the role through the plugin, to that event's question only (nothing in the event is in the argv but the
role's name, which is checked to be a role's name, and the id of the event itself). It can exit non-zero — the mark is not this
plugin's or is spent, the role took another turn, the question is gone, the words are empty or over 2000 characters, the role cannot
take a line just now — and then **nothing was given to the role**: the plugin tells the owner that his answer was not taken, and that he
answers in a terminal. An item id that is not `A-n`, `T-n` or `L-n` gets no argv.

**Answering.** `todo answer`, `todo yes`, `todo done`, `todo park` and `todo ignore`, `zmina keys <role> --choice <n> --dialog <id>` and
`zmina send <role> <text> --dialog <id>` (a turn's question: see below), take `--by <name>`, accepted only when `ZMINA_PLUGIN=<name>`
is set, the crew file has a plugin of that name and no role is speaking (`ZMINA_ROLE` unset, and no Codex session any crew of the node could own: a seat's tool sets `ZMINA_PLUGIN` as easily; a plugin's own run from the ticker or a plain terminal carries no thread); the answer is recorded as the owner's,
with `(answered through plugin pager)` in the dispatcher's note and the log. **A plugin is trusted with the owner's voice** — anything it passes on as his answer is taken as his — **and must
itself check who is talking to it** (zmina cannot: `--by` guards against a mistake, not a forger). The first answer wins: the
ledger refuses a second answer to a closed ask, and a plugin's answer to a waiting task already answered.

### Plugin dialogs — prompts, questions and presses

**Permission prompts and one-shot presses.** The screen of a permission prompt says "Do you want to proceed?" and the call stands above
it, so the role's `PermissionRequest` hook records each call (`hooks/<role>.permission.json`, see the hook paragraph), and a
permission prompt gets a subject, and a card that presses, **only when the call is certainly the one on the screen**:

1. *One call.* Claude Code does not write the session file again while a session stays waiting on a permission prompt, so the prompt
   that follows an answered one in a queue (two sub-agents, parallel tool calls) has the first prompt's wait start. So a call is the
   prompt's only when it is the one call recorded for the role from 5 seconds before the wait began on (the same call twice is one),
   and recorded within a second of it; any different call recorded in that span, of any session of the role, makes the prompt nobody's:
   no subject, nothing told. So does a hook input that could not be read (cut at the hook's 1 MiB bound, not a call): the file notes a
   call it lost, and the wait it may have been of is no one's. A card told before such a call was recorded stops matching the moment it is (its fingerprint covers the call): its press is
   refused (`the question on its screen changed`), and it is closed with `answered` / `gone`. So is a call the file may have had to let go
   of.
2. *A shell call is compared with the screen.* The prompt draws a block under its `Bash command` title (the first such line among the
   last lines: text of a command that looks like a title only makes the block longer, and so fail to match) and above its question; the
   block must be the call's command, and then its description as lines of their own, word for word, with the frame of a box stripped from
   both: not the head of it somewhere among the last lines, where an earlier call's tool line stands, and not a command that holds the
   description's words. Wrapped through a word, or
   cut: the same words, but not comparable as they stand, so `subject_cut` and nothing to press. Another command: no subject.
3. *Any other tool is told, not pressed.* No golden shows another tool's prompt, so nothing of its screen is compared: the event carries the
   subject (when rule 1 holds), no `subject_checked`, `needs_terminal`, and no argv. A card is made for a tool only with an equally strict
   check from a golden of that tool's screen.

Everything else is the same rule at work: a prompt with no record, one the session file does not say what it waits on, and one with no moment
its wait began (0 is no moment) are not told as a card that presses (a wait with a moment is told as `waiting` once it has stood 15 minutes: below). `subject_cut` also says the call has parts the subject does not show that change what runs (a
shell call's sandbox switch, a file call's content: any key but the command, its `description` and `timeout`), that several lines are several
things to run, or that folding changed anything else (a double space, a control character, a hidden mark): the event says `needs_terminal`
and offers no argv, never a working Yes for a call the phone cannot show whole. The subject is in the fingerprint, so two commands never
share an id. The same identity check runs again when a card is pressed: `choose --by` reads the record and the screen again, and presses
nothing unless the call is still certainly the prompt's (`answer it in a terminal`) and the fingerprint is the card's.

**A question** (a wait the session file says is of a question: `input needed`) is told and pressed only when the hook's record of the
question (an AskUserQuestion call) is of this wait and the screen shows that question, words and choices: a prompt that is only the
screen's reading is not one a card presses, whatever the file says. And not when a call is recorded for the role since the wait began (or
the file lost or could not read one), nor when the screen has a permission prompt's title (`Bash command`): the file is not written again
while a session stays waiting, so a permission prompt can follow an answered question under the same words. The same check runs at the
press.

**A role that waits** (`prompt: "waiting"`): a role whose session has said it waits (`status: waiting`) for 15 minutes on end, on what
none of the rules above tells for certain — a permission prompt whose call is not known or not this wait's, a question its hook did not
record, any dialog — is told all the same, so a role stuck on a dialog for hours is never silent. The event has the screen's question
when it reads as one (else the session's words, else `<role> has waited on its screen since Mon 14:02`), its choices as text, the tool,
`task`, `needs_terminal` and **no argv**: the owner answers in the terminal. Its id is of the wait (`<role>:wait-<ms the wait began>:<mark>`),
so one wait is one card, told after `dialog_after` as any dialog and held by `quiet_when_active` likewise; once the role goes on it ends
as `answered` / `gone`. A dialog told as a card that presses is never told as waiting too. With a `notify` command (`notify_on:
blocking`, the default) the same wait is pushed as an item that holds the role up: `waits on you: dev waits on its screen since Mon
14:02`, `$ZMINA_ALARM` `dialog:<role>:<ms>`, again every `notify_again` while that wait lasts.

**A turn's question** (`prompt: "turn"`) is the fallback for a role that ends its turn with a question to the owner written in plain
words, and puts nothing on his todo and nothing on its screen: it is idle, and nobody would hear that he is awaited. Its `Stop` hook
looks in the turn's last reply (`last_assistant_message`: a hook input without it records no question, and a role on an engine with no
such hook — a Codex role — is never told this way) for a `?` (or `？`, `؟`) that ends a sentence — followed by the end of the text, white
space, or closing marks, a full stop, a colon or an ellipsis and then one of those, so a `?` in a URL or a query string is none — and
only in the last three paragraphs of prose of the reply. Fenced code blocks, indented code (a paragraph that opens with four spaces or a
tab), inline code spans, `>` quotes, headings, table rows and HTML comments are not prose, and the items of a list, blank lines between
them or not, are one paragraph. It keeps the reply from the start of the first paragraph that holds one through its end (the owner needs
what follows it too), at most 4000 characters.

The hook writes `hooks/<role>.turn.json` at the end of **every** turn (mode 0600, only from the role's own environment: `ZMINA_ROLE` is the
role, or unset): `session`, `at`, `text` (empty when the turn asked nothing: a record of a turn and no question, never a thing and never a
gap), `prev` (when the turn before it ended, from the record it replaced when that is of the same session) and an `id`, a 16-hex
fingerprint of session, time and text. A record that does not read, or whose id is not its fingerprint, is a gap, as an unreadable screen
is. `_stop-failure`, a compaction or a clear (the role's `SessionStart` hook) and the role's start remove it (the next turn then does not
know `prev`). A plugin is told of a record with text as of any dialog — once the role has stood on it `dialog_after`, held by
`quiet_when_active`, once — and **only while it stands**: the role is up and idle at its input line (a dialog or prompt on its screen
wins), in the session the record is of, and went idle within 10 seconds of the record's time, so a role that took another turn since is not
awaiting it. A turn that ends while background work keeps the session busy is not idle, and is not told: that is a limit. Not when the
role put something on the owner's todo in the turn that ended on the question — an ask it made, or a task it set waiting on him, created
after `prev`, whether it still waits there or the owner has answered, done, parked or set it aside since: it asked, and a card exists (an
ask of an earlier turn says nothing of these words; where `prev` is not known the item must be from 15 minutes before the record on; a
waiting task has only the time its file was updated, so a later edit of it counts as made in the turn that edited it). A turn's mark
is armed in the plugin's armed file as any dialog's is, and the event has `question` (cleaned, cut to 2000 characters), `task`,
`task_title`, no `options` and no `needs_terminal`, and `answer.text` as above. It is read again right before it is told.

The owner's answer goes by `zmina send <role> <text> --by <plugin> --dialog <id>`: the plugin is checked as `todo answer --by` is, and
`--by` and `--dialog` go together. It is taken only while the role stands on the very question the id names (the record's fingerprint,
the role idle in the stand the record is of, as the event is read again before it is told), and once: the event's mark is spent
(as `choose`'s is), so a made-up mark, another plugin's, a second tap and an old card are refused and nothing is given. The words must not be empty or over 2000 characters, and are not
cut; of several lines they are one, white space folded.

The line is **given at once or not at all**: never queued, since a line that waits could be read long after the question it answers is
over. A role that cannot take it just now (lines wait for it, its delivery is held by its plan or by a turn that ended on an API error; when it is typed into, a
draft or a dialog in its prompt, a line not landed) is a refusal, `<role> cannot take it just now: <why>; answer in its
terminal`, exit 1: the mark is given back, the record stays, nothing is queued, logged as answered or noted, and the card stays open. Only
a given line is recorded. It is a line of zmina's, never typed as the owner's own, so it does not move the owner's last line to the role,
and he is not marked as at the machine, and it names its question, so that even read late it is not taken for the answer to another: `[zmina] The
owner's answer to the question your turn ended on at 09:30 («<its first 120 characters>»), given through plugin pager and recorded in the
ledger (zmina log): «<words>»`. In it the words are cleaned (control characters gone, white space folded, a session tag masked), `«` and `»`
in them are `‹` and `›` so that no word of theirs leaves the quotation, and a `[zmina` is broken to `(zmina`. The ledger has it as an `answered` event of the role, `its turn's question:
«<words>» (answered through plugin pager)` (the words cut to 200 characters, `zmina log`), which a role that has to be sure of the line
reads before it acts on it: a record for the role to read, not proof against another role with a shell, the standing of every `--by`
channel. The question's record is cleared (its text, not its time), so the card ends at the next look: `answered` with `how: answered`, `by:
plugin pager` and the words as `text`. When it cannot be cleared the answer was given all the same: exit 0, a `plugin-error` in the log, and
the spent mark refuses a second one. A question that ends any other way (the role took another turn, whoever sent it — the card, a terminal,
the cockpit) ends as `answered` with `how: gone`.

What remains, by design: between the last check of a press and its keys pass some milliseconds, and a prompt answered at the terminal in
that instant puts the keys into the next one queued; the same call asked twice in one wait is one call, so a card told for the first presses
its identical twin (same tool, same input, same words); and a plugin must show an option's `detail` as well as its `text` (a choice such as
`Yes, and don't ask again for …` carries its scope there when the screen wraps it), for what the owner presses to be what he reads.

A press through a plugin is **one-shot**, and of one wait: the event's id carries a mark kept armed in `plugins/<name>.armed.json` (apart
from the told file: the delivery and the choose both write it, each under a short lock) together with the moment the wait began, and `choose
--by` spends it right before the keys go. A used card is refused with `this card was used already`, though the same question is still on the
screen: a second press, a double tap, a retry of the plugin's own network call. A card whose question was answered (its `answered`, the
settling of a plugin that takes none, a queued event cancelled, one given up all disarm its mark) says `this card is not armed`, as does one
never told or two days old; one of an earlier wait of the same question (answered at the terminal and asked again, with the very same
words) is refused with `of an earlier wait`. A press by anyone (a card, a hand, the cockpit) spends every plugin's marks of its wait, so a
second plugin's card of the question presses nothing after the first's; keys that could not be sent give the mark back, but not after a tmux
that did not answer in time (they may have landed). Every plugin told of the question is then told how it ended: `chosen`, by whom, and what.
`choose --dialog` reads the screen last, right before the press, and presses nothing unless it still has the fingerprint (`the question on its
screen changed: look again`); `--by` requires `--dialog` with a mark. A dialog is read again right before it is told, as an item is, and a card
waiting for its retry is held to the same: if the question was answered and asked again meanwhile, the old card is not sent and a fresh one is
told. A prompt answered and asked again in the same breath is a new wait: the old card is closed (`answered`, `gone`) and the new one told with
a mark of its own. A mark that cannot be written is said once (`plugin-error`) and nothing is told of the question meanwhile. `zmina keys
<role> --choice <n>` by hand needs no `--dialog`: the owner reads the screen himself; it presses choice n as the arrows and Enter would, only while the
session says it waits on a dialog, and is the CLI of Chat's `choose`. The cockpit shows a prompt's subject under the same rules, and says when it
is cut or was not checked against the screen. `plugin test` and `plugin deliver` refuse a role, and a role that says `--from hand` is refused, so it holds none of
the owner's pushes.

### Plugin sources — work from outside the crew

A plugin with `source:` also brings work in from a tracker and is told what became of it.

```yaml
plugins:
  - name: tracker
    on: []                       # needed beside source: : the events of the whole crew it is told of, private questions included
    source:
      every: 1m                  # how often it is asked for work (default 1m, the least)
      max_open: 3                # optional: its items here at once, those that wait among them (default: no limit)
      place: beta                # only in a crew over nodes: the one node that asks it (default: home)
      on: [ask, answered]        # ask, blocking, dialog, answered, about its own tasks only (default: none)
```

**An item is an order.** With `bypass: on` (see "Permission prompts") it starts at once, its `check` included; with `off`, or nothing set, it waits for one yes
of the owner. So whoever may file work for this crew in the tracker can run commands on this machine: that is settled in the tracker, zmina
does not judge it.

The crew check refuses a source with no `on:` beside it. An older zmina ignores `source:` and takes `on: []` for the
default, so it would tell a tracker the crew's own questions: every node runs this build before the crew file has such a plugin.

`pull` is the one event whose stdout is read: `roles` (the seats an item may name), `free` (how many items more are taken; only with `max_open`), `held`
(`[{id, rev, task, messages}]`: what the crew has, which renews its claim). The plugin claims an item in the tracker before it prints it. It
prints nothing, or one JSON object of at most 1 MiB and 200 entries:

- `items`: `id` (one printable word, the key) and `title`, and as wanted `text`, `rev`, `url` (http or https), `by` (who ordered it, for the record), `due`,
  `kind` and `project` (for the routes), and `task new`'s `role`, `repo`, `worktree`, `check` (one command line; it needs `repo` and `worktree: true`), `criteria`,
  `class`, `budget`. Any other key is ignored. `text` and `criteria` are at most 20000 characters together; an item over a bound is refused, never cut.
- `changes` to what is held: `{id, change}` with `change` one of `edited` (with `rev`, `title`, `text`), `message` (with `message_id`, `by`, `text`),
  `cancelled` (with `by`, `text`) and `lost` (the claim is another crew's now).

A reply that does not read, is over the bound or comes with a failing exit is taken not at all. `work` tells of an item: `id`, `seq` (one
more with each report of it), `task`, `state` (`asked`, `taken`, `refused`, `started`, `waiting`, `review`, `done`, `dropped`, `parked`), `role`, `at`, `on` (whom a waiting
task waits on: `owner`, `other`, `pace`), `reason` (of a refusal: `role` or `repo`, not there on this crew, `full`, `invalid`, `owner`, his no). `result` carries `id`, `seq`, `task`, `revision`, `sections` (the
role's handoff sections by name), `note`, `url`, `refs`, `at`.

The task is filed by `source <name>`, which ranks as the owner: its role, repo, worktree, check, criteria, class and budget are used as given, its text is what the
task asks, and `task show` says who ordered it. What the item leaves out comes from the routes and the defaults; one that no route places goes to the
dispatcher, who finds a seat for it.

**The yes.** An item that waits is a question on the todo (`decide`): its check, role, repo and all of its text. It is no task yet, is held (its claim is renewed) and counts for
`max_open`. The yes counts from the owner or a plugin he answers through, not from a role that records it; then the item is filed as it was shown. Any other answer is a no, and
holds until the item's `rev` changes. An edit, a message or a cancel at the source takes the question back, and the first two ask anew. `zmina bypass on` takes
what waits without a yes; `off` leaves the tasks that are open as they are. The log has `source-asked`.

**When it is asked.** By the plugin's delivery, after its events, on the one node it is placed on, once `every`; never while the shift is
stopped, so the claims run out. The seat is handed the task at once, or started on it; a task waits for its
class's pace as any does.

**One item is one task, for ever.** The key is the plugin and the item's `id`, kept on the task (`source`) and in
`plugins/<name>.source.json`; either alone is enough, so a crash between the two, or an older zmina that rewrites the task, files nothing twice. An item
whose task was closed is not filed again: new work has a new `id`. While that file or any task file does not read, no work is asked for. A
refused item is judged anew each time it is offered. The log has `source-task` (with the keys that were ignored) and `source-refused`.

**What it is told.** Each beat compares how an item's task stands with what the source took last, and sends the difference: `work` for a
state, `result` before the `done` it belongs to, `done` only once the crew's own review is over (`review` until then). A state that came and
went between two beats is not told; a reopened task is told again; an item offered again is told how it stands. The node that asks is the one
that tells, and a stopped shift tells what is already done. Of a drop only the state goes, not its note. The task's packet tells the seat that
its result is read outside the crew.

**Questions.** With `source.on`, the source is told of the owner's questions about its own tasks: `ask`, `blocking`, `dialog` and `answered`, as any
plugin gets them, and of no other. `on:` beside `source:` is the whole crew's. An event about a source's task carries `source`
(`{plugin, id}`: the item), for every plugin that gets it. A dialog has it only while the role holds that one task: with several, which it is about
is not known, and the source is not told. The answer is the owner's: a tracker shows the answer argv to nobody else, the item's author included.

`examples/plugins/zmina-plugin-dir` is a whole source to read and to start from: a folder of JSON files that several crews share.

**Changes.** They are for held items; one for an item that is not held does nothing. The plugin offers a change again until `held` shows it: an
`edited` until `rev` is the new one, a `message` until its `message_id` is in `messages` (the last 50), `cancelled` and `lost` until the item is
gone from it. Each is taken once. An `edited` and a `message` go to the end of the task's asked text, and the seat is told in a
line to read it with `task show`; its role, check and criteria stay as they were. `cancelled` drops the task, uncommitted changes or not: the worktree stays, and
the seat is told to stop. `lost` drops it the same way, and nothing more is told of that item. A task that leaves this crew file with `zmina move`
is closed here as dropped, and that is what the source is told: finish or cancel a source's work before such a move. A dropped task is reopened by the owner as any
is. The log has `source-change`.

**A report is never dropped.** One the source does not take (any exit but 0, or past the deadline) is tried again after 1, 5 and then 15
minutes, under the same `seq`, for as long as it takes; the reports of other items go on. After a crash the same report may come twice: a plugin
keeps the highest `seq` of each item and ignores one that is not higher. `plugin ls` has the last pull, the tasks open and the reports that
wait; `doctor` names an item whose report failed four times or more, and `zmina plugin give-up <name> <item>`, the owner's alone, drops that one
report. The log has `source-told` and `source-given-up`.

### Plugin delivery

**Delivery.** The beat starts `zmina plugin deliver --beat` (hidden; a role refuses it, and a Codex session as for `crew push`: it is the ticker's and the owner's, and the log names who
ran it) detached, as it starts the lessons run, and never waits for it:
a plugin may take its whole deadline. It reads the todo and the screens under no state lock and serves the plugins in
parallel, each one's events one at a time, each in a process group of its own that is killed at `timeout`; one that fails
is not asked again that beat; at most 10 events per plugin per beat (the rest wait). A delivery that outlasts its beat keeps
its plugin's lock (`plugins/<name>.lock`): the next beat skips that plugin. What was told is kept in `plugins/<name>.told.json`,
one small file a plugin, apart from `state.json` (nothing in the state moved), pruned after 7 days: an event goes once and
`answered` goes only to a plugin that was told — but delivery is **at-least-once**: a run that timed out after the plugin had
acted, or a crash between a run and its record, sends the event again with the same line, so a plugin dedupes by `id`. An ask open before the plugin was first looked at is not new to it (only one
that holds a role up is told, as `notify_on: blocking` does). An unanswered **decide** is told again — a day after it was
told, then three days after the first time, then no more (a look is never told again: the owner's digest has it) — as the same event and id with `repeat` (1, then 2), which a plugin that
dedupes by `id` takes as "show it again"; a repeat whose every try fails is given up, and the next waits its span from then.
Nothing else is repeated (`notify_again` is the push's). A run
that fails (non-zero, past the deadline, a program that is not there) is tried again after 1, 5 and 15 minutes, then dropped
with one event `plugin-failed` in the log; a delivery is `plugin-told` there, each with the plugin's stdout and stderr cut to
4 KB; what else the delivery has to say (a try that failed and will be repeated, a program that does not resolve, a file that did
not save) is `plugin-error`, cut. A delivery that holds its plugin's lock longer than `10 × timeout + 2m` looks stuck: `doctor`
says so. An event queued for a retry whose item was closed meanwhile is never sent, and an item is read
again right before it is told, so one answered since the look is not paged. A program that does not resolve (not found,
refused) is a mistake of the setup, not of an event: nothing runs, no try is spent and nothing is dropped; `plugin ls` and
`doctor` say so, and what waits goes once it resolves. An item dropped after its tries that is still open gets one more go once
the plugin has taken another event, and is never forgotten while it is open. An item told as `ask` that later holds a role up
is told once more, as `blocking`: a plugin keeps one card per `id` and upgrades it. A look that could not read an ask or task
file, or a role's screen, withholds only the entries of that item or role (`last look partial` in `plugin ls` and `doctor`);
the rest is judged as ever.

`quiet_when_active`: while the owner was at the machine within the span — he typed a line to a role (Chat, a terminal, Remote
Control; the activity that postpones a restart) or answered in a terminal (`plugins/owner.json`; an answer through a plugin
does not count) — `ask`, `blocking`, `dialog` and `reminder` are held for that plugin, and sent when the span passes if the
item is still open, so what he answered at the keyboard never pages. The hold is bound by the item's age: one that has waited
the span (a dialog: has stood it) is sent whatever he does, so a busy owner never starves a push. `answered` is never held.

| Command | Does |
|---|---|
| `zmina plugin ls [--json]` | each plugin: its program's path or `not found` (with where it was looked for, or why it is refused), the events it is told of, its last run and how it ended, what waits for a retry. |
| `zmina plugin test <name> [--event ask]` | run the plugin once on a made-up event (`ask`, `blocking`, `dialog`, `reminder`, `answered`; for a source also `pull`, `work`, `result`) marked `"test": true` and print the outcome, exit code and what it printed; exit 1 when it failed. A `pull`'s reply is read, and each item is told what the crew file makes of it (taken for a role, or refused and why); nothing is filed. It touches no todo item and keeps no record. |
| `zmina doctor` | a `plugins` line each: the program (ok), `program not found` or refused, or the last failure and when, with what waits for a retry. |

`examples/plugins/zmina-plugin-log` is a short POSIX `sh` plugin that appends each event line to the file named by
`ZMINA_PLUGIN_LOG` (default `$ZMINA_CREW`'s directory, `plugin.log`); copy it to `<crew dir>/plugins/log` (`chmod 755`) and add
`- {name: log}` to see the contract at work. A real plugin reads one line from stdin, decides what to show, and answers by
running the argv of `answer` — after checking for itself that the answer comes from the owner.

