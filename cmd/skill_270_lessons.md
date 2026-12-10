## Lessons — rules the roles learned, merged by the owner

A role that learns a lasting rule (a trap, the owner's correction, a check that failed twice) files it as a lesson;
it never edits CLAUDE.md, AGENTS.md, an AGENT.md or its own memory for it. A crew with `lessons: on` sorts the waiting
lessons once a day into ONE draft merge request on its own agentic-os, one commit per lesson; the owner's merge is the
only way a lesson applies, unless the crew sets `lessons.merge: auto` (below): then zmina lands the lessons that need
nothing of him itself. zmina never merges, approves or closes an MR. Off by default: zmina is public, and the run
costs money and pushes a branch.

| Command | Does |
|---|---|
| `zmina lesson add "<rule>" --why "<why>" --applies every\|role\|task\|unsure [--in-file p] [--task T-n]` | file a lesson (role from `$ZMINA_ROLE`, `--from` to name another); prints `LS-<n>`. The same rule the same role filed already (case, spacing and a closing full stop aside; in any state) is that lesson: its id again, `you filed this rule already` on stderr, nothing new, event `lesson-dup` (a checkpoint's lessons section the same). `--file <md>` (or `-`) takes several in the format `### rule` / `Why:` / `Applies to: every seat \| this role \| one task \| not sure` / `In a file already: <path> \| no`. A lesson that carries a secret or a customer's data is refused whole, naming its place in the input (`item n`, never an id: ids are `LS-n`), the rule and line, never the text: provider tokens, private keys, JWTs, URLs with a password, Stripe keys, Telegram bot tokens, long random strings (not a git hash, not names made of words), hex runs of 48 or more, IPv4 outside the documentation ranges, mail other than example.* and no-reply, and the crew's own words (`lessons.deny`). |
| a checkpoint or result with a `lessons` section | the section (same markdown) is filed as lessons and leaves the record; a refused one is said on stderr, the record is saved. Add `lessons` to the crew's handoff shape to ask for it: the record is held to the shape without that section, so a role that learned nothing leaves it out or writes `none`. |
| `zmina lesson ls [--all]` / `show <id>` / `drop <id...> [--reason]` | the waiting lessons (all: also in an MR, merged, dropped, reverted) and the line ls shows; one whole; drop waiting ones. A lesson is `LS-n` everywhere it is shown; `show` and `drop` also read `ls-n` and a bare `n`. |
| `zmina lesson triage [--dry-run]` | run now (the ticker runs it daily); `--dry-run` runs both passes and prints the plan, pushes nothing, works with lessons off. |
| `zmina lesson revert <id>` | the owner's hand (a role is refused, and a Codex session as for `crew push`): take back a lesson zmina merged itself — its commit reverted on the branch, the roles' checkout brought up, the lesson `reverted`; its rule is not filed or merged again. Below. |
| `zmina lesson prune [--dry-run] [--hand]` | the weekly prune pass now (below); `--dry-run` runs both seats and prints the verdicts, pushes nothing, records nothing but the cost, works with pruning off; `--hand` reads the hand-written rules too, this pass. |

The crew file: `lessons: on`, or a block — `repo` (default: the git toplevel of the crew's `agents:` dir, i.e. its own
agentic-os), `branch` (default: origin's default branch), `at` (HH:MM, default 06:00, the crew's clock), `model`
(default opus), `budget` (dollars a run, default 8), `week_budget` (dollars a week from Monday, default 50), `deny` (a
file of the crew's own words, one a line, `#` lines and blank ones skipped, matched as whole words in any case; a relative
path is the crew file's directory's; named but unreadable, every lesson is refused and no run starts), `targets` (`{<role>: <path
in the repository>.md}`: where the lessons of a role with no `<agents>/<role>/AGENT.md` go; without one, the repository's
`AGENTS.md`, else its `CLAUDE.md`, under a heading for the role; a path with `..`, a pattern or no `.md`, or a role the crew
does not have, is refused), `merge` (`mr`, the default: the draft MR the owner merges; `auto`: zmina lands what needs
nothing of him, below; another value is refused), `probation` (how long a lesson zmina landed stays on trial: `14d`,
`72h`; default 14d), `prune` (the weekly pass that offers rules to take out, below; off by default), `enabled: false`
(keep the block, off). Its roles hear a boot line: lessons go to
`zmina lesson add` or the checkpoint's lessons section. Every role but the dispatcher is also pointed, at boot, to the
file its landed lessons are in (its own `AGENT.md`, else its `targets` file, else the repository's `AGENTS.md` or
`CLAUDE.md`) as an absolute path, to read before its first task and again when a task starts in another repository, since
a seat working there loads only that repository's files; no line while the file does not exist. A role with its own
`AGENT.md` is pointed at the repository's `AGENTS.md` (else `CLAUDE.md`) as well, where a lesson for every seat lands,
when that file exists and is another file; one file is one path.

The run (once a day after `at`, only when lessons wait and the week's budget has room; the
ticker starts it as a process of its own, output in `<state>/lessons/run.log`): fetch origin, cut `lessons/<date>`
from `origin/<branch>` in a worktree of zmina's own (the checkout's unpushed commits are not in it), then two
read-only passes of `claude -p` under the crew's `namespace`, so with its roles' login (`--restricted --tools
Read,Grep,Glob --permission-mode dontAsk`: no settings file of
the user's — no hooks, no bypass mode —, file tools confined to the worktree, no other tool, no MCP; `--max-budget-usd`,
a pass that fails without a cost counted at its whole budget; answers held to a JSON schema):
the sorting seat (60% of the run's budget) gives every lesson a verdict — every seat -> CLAUDE.md/AGENTS.md, one role
-> its AGENT.md (or its target, above: the brief names every role's file, and never has the seat ask the owner where a
role's boot document lives), skill -> its SKILL.md, written already, stale, drop (models, budgets, permissions, hooks, credentials
are the owner's), conflict -> a question, never an edit — and the smallest edit; the checker (40%) reads each
proposed edit again on its own and holds back a duplicate, a conflict, a wrong file or an unclear text as a question,
and says of each whether it `widens` what a role may do (a permission, an exception, a step it may skip, an action
without asking) rather than restricting or clarifying it; an answer without that word counts as widening.
zmina applies what passed: only CLAUDE.md, AGENTS.md, `<agents>/<role>/AGENT*.md`, the `targets` and `skills/*/SKILL.md`, existing
regular files with no symlink on their path, the old text found exactly once, at most 40 lines, the edit and the
commit message scanned again; one commit per lesson (the rule,
`Why:`, `From:`, `Lesson: LS-n`). It pushes that one branch and nothing else, through the repository's own
pre-push hooks (a refusal fails the run, the lessons stay new, and the daily run is held — `held after a refused
push` in ls — until `zmina lesson triage` by hand pushes) (refused unless its commits over origin
are exactly the run's, each naming its lesson and changing only its file) with GitLab push options that open a draft
MR into the branch and remove the source branch on merge; its title starts with `Draft: `, which GitLab takes as a draft
on every version, option or not. Then it reads the MR back with `glab`, or `gl` with a profile for the forge's host
(`$GL_CONFIG` first), and logs `lessons-draft`: `draft <url>`, `NOT A DRAFT <url>`, or the pushed ref when nothing on
the node could read it. A remote without push options gets the branch, and the todo says to open the MR by hand. The run's budget is the smaller of `budget` and what is left of `week_budget`; a
week with under $0.50 left skips the day's run (`triage-skipped`, once a day). Each run's cost is logged (`lessons-cost`) and `zmina usage` shows
`Lessons triage $x: <crew> $y (n times)` per crew, peers too with `--all`. Every git call of a run ends: two minutes
for a local one, five for one that talks to the remote (`fetch`, `push`, `ls-remote`), killed with what it started
when no terminal drives the run (the daily run is detached); a remote that never answers fails the run, it does not
hold it; so does a call of the sorting or checking seat (`claude -p`): twenty minutes, then it fails the run the same
way. A lesson, or the owner's todo, that a run could not save does not stop it recording its MR: the failure is a
`lesson-state-failed` event, a note for the dispatcher and the run's last error (`ls`, doctor), and `zmina lesson
triage` by hand exits with it.

The owner gets one todo per MR: its url, each lesson and its file, what was dropped and why, the questions, and how
many new lessons wait for it (`zmina ls` shows `lessons: 4 waiting · MR open <url>`). New lessons do not wait for it to
close: while it is open (its todo not marked done), the day's run cuts its worktree from the MR's branch as the remote has
it, commits the new lessons on it and pushes the branch on (no push options: the MR takes the commits), the same guard
held to the commits over where it began; the todo gains `Added <day>:` with their lines, the open MR's lessons and tip
grow, event `lessons-folded`. A run's questions, when it commits nothing or folds into the open MR, are hygiene, not the
owner's: they go to the dispatcher as a note of their own, `ticker: Lessons: questions (not put to the owner: …) …`
(event `lessons-asked`), which answers what it can and asks him, with `zmina todo add`, only what only he can answer; the
plugins are told nothing. A `Lessons: questions` todo an earlier build put on his list goes to the dispatcher the same way
on the beat, whole, and closes as done (`lesson questions go to the dispatcher now, not to the owner; zmina moved it`). A question the owner was asked before — the same rule and words, only the id of the
`LS-4 (<rule>): …` head zmina gives a lesson's question aside, as when the same rule is filed again — is not asked again
(its lesson is dropped, `asked before: …`; event `lessons-asked-before`); the same words about another rule are another
question, and a question in the run's own words keeps the id it starts with. A question counts as asked once its note
is queued (or, for a new MR, its todo is written): then its lesson rides with the MR the run pushed (settled with it) or, nothing pushed, is dropped as asked.
When that fails (the dispatcher's notes are at their cap, the todo does not write) the question is not remembered and its lesson stays new, out of the MR's lessons, so the MR's
merge or close leaves it alone and the next run asks it. The lessons state keeps the last 500 asked. A branch the remote no longer has fails the run; one settled while the run went is pushed
again and its todo says to open the MR by hand.
Hourly, and when the owner marks the todo done (then every 5 minutes while the forge cannot be reached), the ticker
looks at the MR (an answer about a tip or lessons a run changed meanwhile settles nothing: event `lessons-recheck`, and the
next beat asks again): merged (its tip on origin's branch, or —
a squash or rebase merge — origin's commits since the base naming every lesson, or its files carrying every line the
lessons added) or its branch gone (closed) — then the lessons are merged or dropped, the todo is done, and the checkout the roles read is fast-forwarded
when it is on that branch, clean and not ahead; otherwise zmina leaves it alone and adds a check with the one command,
`git -C <checkout> pull --no-rebase origin <branch>` (a merge: the owner's unpushed commits stay as they are). doctor,
for a crew with lessons on: the repo found, a dry-run push that would go, claude on PATH, a checkout ahead of origin,
the last run's failure, an auto merge held. Lessons, runs and MRs are per crew and per node: a crew on another node runs its own.

### Auto merge: `lessons.merge: auto`

The owner opts a crew in; the default stays the draft MR. A lesson lands without him only when both passes passed its
edit, the checker said it `widens` nothing, it carries no question of its own and no question of the run names it
(the plan's, a conflict's, the checker's hold: its `LS-n` head, or its id anywhere in the words), it repeats no rule on probation (below), and, when it changes when a skill
fires, its trigger test passed (below). Everything else goes as without auto: a widening lesson, one the checker gave
no `widens`, one with or named by a question, one that repeats a rule on probation, a skill trigger without a passing
test, to the draft MR (or folded into the open one; the todo says `not merged by zmina, LS-n: <why>` for a gate); a
conflict or a question to the dispatcher, an edit's own question too.

Probation — a gate for the owner's eye after the merge. A lesson zmina landed is on probation for `probation` (default
14d) from its landing. The same mistake filed again meanwhile means the rule did not hold: the same role filing the same
rule (the `lesson-dup` path), or a run's sorting seat — told every rule on probation with its id — giving a new lesson
`written` with `same: LS-n`. Then the rule is marked relapsed (`lesson-relapse`), and the owner gets one look,
`Lesson did not hold: LS-n`, with both texts (the merged rule and why, the new filing and why, who and which task), and
the revert command. A relapsed rule, and any lesson the seat says repeats one (`same`, or the same rule), is never landed
by zmina again: it goes to the draft MR. A rule that relapsed before adds only an event. Costs: the dup path nothing; the
seat's brief grows by a line per rule on probation (cents at most); no extra model call.

Skill trigger test — before a lesson that changes a `skills/*/SKILL.md` frontmatter (its name or description: when the
skill fires) lands, the edit is tested on Claude Code's own `claude plugin eval`: zmina writes a plugin of its own
(`zmina-lesson-trigger`, under `<state>/lessons/work/trigger`, removed after) holding that one skill as the edit leaves
it, and two cases of the sorting seat's phrases (`trigger_yes`, a plain phrase the skill is for; `trigger_no`, a close
one it is not for), each graded by `tool_used` alone — the Skill tool called with `zmina-lesson-trigger:<skill>`, and
never called with `<skill>` under any plugin (`arm: both`). It runs `--trust-plugin --ablation none --runs 1
--threshold 1 --no-publish --json` on the run's model under the crew's namespace (its login and skills: one of theirs
that fires instead fails the test), with `--max-cost-usd` a tenth of the run's budget, at most $1 and at most what the
run has left of its budget after the seats and the tests before (whole cents down), and ten minutes. Passed (both cases
scored 1, the run whole) the edit lands; failed, no phrases, no test on the node, or no budget left for it (`the run
has no budget left for its trigger test`), it goes to the draft MR: the tests never take a run over its budget. An edit of a skill's body is not tested. Cost: two short headless sessions, no judge — about $0.05 per tested
lesson on sonnet, a few times that on opus; it counts in the run's cost and the week's budget. zmina writes no edit the pipeline does not write anyway: the same files, the same checks, one commit per
lesson.

How it lands: a plain fast-forward `git push origin <sha>:refs/heads/<branch>`, no MR. Four rules hold it: (1)
fast-forward only, never forced; (2) a protected branch or a refusing hook is obeyed, never worked around: the fallback
is the draft MR, and its todo says why the lessons were not merged; (3) the push carries exactly the run's lesson
commits over the origin tip this run fetched (with an MR open too: never the MR's older base), each naming its lesson and changing only its file (the draft push's guard; no
unpushed commit of the checkout goes); (4) a lesson that widens what a role may do, a conflict or a question never
rides it. A fast-forward keeps the sha the revert command and the probation name, and the result is known in the run
that writes the owner's look. A crew whose rules repository gates merges on CI keeps the default (`merge: mr`): zmina
does not merge through the forge. With no
MR open the run's branch carries the landed lessons first and the rest on top: once the target has the first, the
draft MR (pushed after) offers only the rest. With one open, the landed lessons are committed in a worktree of their
own cut from the target's tip as this run fetched it, the rest fold into the MR; an edit that does not apply on the target (the seats read the MR's
files) folds in too. The local branch of a run that only landed goes. Then the checkout the roles read is
fast-forwarded when it is on the branch, clean and not ahead; else the owner's look gives the one command, as after a
merged MR. Event `lessons-landed`; each lesson is `merged` with its commit.

A refused push is no failure. The target moved during the run (`fetch first`, `non-fast-forward`): the lessons go to
the draft MR this time (with an MR open: they stay new for the next run), nothing is held. Any other refusal (a
protected branch, a pre-receive or pre-push hook): the same, event `lessons-auto-refused`, and the scheduled runs land
nothing — every lesson to the draft MR as without auto, `auto merge held after a refused push` in ls, a doctor warning
— until `zmina lesson triage` by hand lands one (event `lessons-auto-held`). A failed MR push after a landing still
records the landing.

The owner gets one look-class todo per run that landed, `Lessons merged by zmina`: each lesson, its file, its commit and
its revert command, `zmina lesson revert LS-n`. That command is the owner's hand (a role is refused): it fetches, cuts a
worktree of zmina's own from `origin/<branch>`, runs `git revert` of the lesson's commit there and pushes that one
commit as a fast-forward (refused unless it is one commit undoing exactly that commit's files; one that does not apply
cleanly, a later edit having touched its lines, is refused with a word to revert by hand), brings the checkout up, and
marks the lesson `reverted`. While a prune pass works the repository it refuses (`a prune pass is going since <time>`)
and is run again once the pass ends. A revert made by hand (git revert, the forge's Revert button) is noticed by the next run:
any commit on the target whose message says `This reverts commit <sha>` of a landed lesson marks it `reverted` (event
`lesson-reverted`). A reverted rule stays out: `zmina lesson add` of the same rule (case, spacing and a closing full
stop aside), by any role, is that lesson (`the owner reverted this rule` on stderr, nothing new); a run drops the same
rule waiting (`the owner reverted this rule (LS-n)`) before the seats read it, and tells both seats every reverted
rule, so a rewording is dropped or held as a conflict. Only a lesson zmina landed itself has a commit of its own to
revert; one merged through an MR is taken back in the repository.

### Prune — taking rules out, by the owner's merge

Lessons only add lines, and every role pays for every line of CLAUDE.md, AGENTS.md and its AGENT.md on every turn.
`lessons: {prune: on}` (off by default; a block: `day` mon..sun, default mon; `budget` dollars a pass, default 8;
`hand: true`; `max` rules a pass, default 60; `enabled: false`) adds a weekly pass beside the triage, on the same
machinery: the lessons block's repository, branch, model, `at`, `deny` and `week_budget` (the pass's cost is logged as
`lessons-cost` `$x prune` and counts with the daily runs; `zmina usage` sums both), a worktree of zmina's own cut
from `origin/<branch>`, two read-only `claude -p` seats as the triage's (60% / 40% of the pass's budget, answers
held to a JSON schema, twenty minutes a call), the same file allowlist, and the edits and commit messages scanned.
It runs once a week, on the first beat at or after `day` at `at` (a machine asleep then runs it later that week; a
pass never run goes at the first beat after it is turned on), never while the triage runs (nor the triage while it
does), and not while its MR is open or the Claude plan is held.

The rules: every commit on the target branch that names a lesson (`Lesson: LS-n`), per allowed file, the lines it
added that the file still has (a rule whose lines are all gone is no rule any more), those read longest ago first,
`max` of them, leaving out a lesson zmina landed while it is on probation (a removal then would leave it merged with
its lines gone: a relapse counted against a rule no longer there, the same rule free to land again); the pass reads it
once its probation ends, the counts say how many waited (`(n more on probation, left for later)`), and a verdict on
another rule whose edits would leave one of its lines fewer times in the file (any part of the line taken or changed)
is not applied; with `hand`, also the rules nobody filed, which the seat finds in the files and quotes (id `H-<hash>`
of the file and the words, the same every week, listed only when they go). The seat gives each a verdict with the
smallest edit: `keep` (when unsure), `merge` (another rule says the same or more: `with` that rule, copied exactly;
a second edit may add the point this one has to it), `stale` (`evidence_path` a file of the repository that shows it
no longer holds, `evidence` what in it), `contradicts` (`with` the rule that stands, `evidence` why: the newer, or
the owner's recorded decision). Models, budgets, permissions, hooks, credentials and security settings are kept.
There is no "never needed" verdict: a rule earns its place by a mistake that did not happen, which nothing zmina
records shows (no event names the rule a turn followed), and the pass does not read transcripts' text; such a rule
stays until it turns stale or repeats another. The checker reads each removal again on its own (is the evidence true,
does the other rule cover it, do the two really contradict, does the edit take out more, does the text left read
right) and a removal it does not pass is held back. zmina then applies only what it can also check itself: a
removing verdict with its evidence (stale: a path the repository has; merge, contradicts: the other rule found in
the instruction files, and still there after the edits, a merge's as its second edit widened it, so an edit taking
out both is refused), one or two edits on allowed regular files, each old text found once, at most 40 lines, the
files shorter afterwards, the rule no longer whole in its file, the new text and the message scanned; one commit per
rule (`Prune LS-n (<verdict>): <rule>`, then `Rule:`, `Verdict:`, `Evidence:`, `With:`, `Reason:`, `Prune: LS-n`).

It pushes that one branch, `lessons/prune-<date>` (`-2`, `-3` when the name is taken, cut with its worktree in one
step; a pass that pushes nothing deletes only a branch it cut itself, never one of that name it found or
another cut meanwhile, only when its history over the base is exactly the pass's own commits and only while it is where
the pass left it; any other is kept and said), refused unless its commits over the base are exactly the pass's,
each naming its rule and changing only its files, through the repository's pre-push hooks, with the push options of
a draft MR (never one that merges it). zmina never merges, approves or closes it, whatever the lessons block says of
merging: taking a rule away is the owner's. Its record is its own (`<state>/lessons/prune.json`), apart from the
lessons' open MR. The owner gets one todo, `Rules to prune: MR to review`: the MR, each rule with its verdict, the
rule it merges into and its evidence, each changed file's size before and after in bytes with who saves it (`about
<n> tokens on every seat's turn` for CLAUDE.md and AGENTS.md, `each turn of <role>` for a role's file, `a turn that
loads the skill <s>` for a SKILL.md; a token taken as four bytes), the total, what was held back and why, and how
many rules were read and kept. A pass that takes nothing out logs `prune-none`, and what was held back goes to the
dispatcher as a note. Hourly, and every 5 minutes once the owner marks the todo done, the ticker looks at the MR:
merged (its tip in the target, the target's messages naming every `Prune: <id>`, or every line it took out gone from
the target's files) or its branch gone (closed): the todo is done, events `prune-merged` / `prune-closed`, and the
roles' checkout is brought up as for the lessons (or a `Pull the pruned rules` check with the one command). A refused
push holds the weekly pass until `zmina lesson prune` by hand pushes. `zmina ls` adds `prune MR open <url>`, a hold or
the last failure; doctor adds when the pass runs and what it reads, and its last failure. Events: `prune`,
`prune-mr`, `prune-draft`, `prune-none`, `prune-failed`, `prune-skipped`, `prune-merged`, `prune-closed`.

