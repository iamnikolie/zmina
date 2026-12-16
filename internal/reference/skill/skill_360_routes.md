## Routes — which seat takes a piece of work

The crew file's `routes:` key is the routing table the dispatcher keeps in its head, as data: an ordered list of rules,
and the first rule that matches and yields a seat wins. The kinds of rule are fixed, one for each rule the dispatcher
has always followed; there is no expression language. Rule 1, the owner naming the seat, is not a row of the table:
it is naming the role yourself. The table is advice: it picks among the seats the crew file names and never decides
what the work is (its kind, its project when no repo says it, whether it is one task or two stay the dispatcher's
judgment). A crew file without `routes:` behaves as it always did.

```yaml
routes:
  - other_crew: {repo_under: ~/work/acme-lg, tell: box/acme}   # rule 0
  - other_crew: {repo_under: ~/work/acme-erp, tell: box/erp}
  - continuation: {fresh_over: 80}                              # rule 2
  - project: {app: dev-api, docs: scribe}                       # rule 3
  - kind: {design: designer, film: director}                    # rule 4
  - review:                                                     # rule 5
      first: reviewer                                           # the first review of a task
      again: [codex-dev, dev-api, dev-web]                      # a re-review: not the author, nor its model family
      # same_family: on                                         # a separate seat of the author's family may review too (default off)
  - pool: {seats: [dev-api, dev-web, codex-dev], by: limits}    # rule 6
busy: copy-or-pool                                              # rule 7, applied to every seat picked
route_override: optional
```

| Rule | Matches when | Picks |
|---|---|---|
| `other_crew: {repo_under, tell}` (0) | `--repo` is `repo_under` or below it (`~` or a path relative to the crew file; symbolic links followed). Any number of rows. | `tell`, a `<node>/<crew>` that is not a seat: the work is another crew's. Action `tell`. |
| `continuation: {fresh_over}` (2) | `--after T-n` | The seat that held T-n (its copy `dev#2` if that is still there, else its role). When its conversation fills more than `fresh_over` percent (1 to 100, default 80) of what it may fill — the role's `context_max`, else its `restart_at` — a fresh copy takes it, the next free number from 2 to 9 (action `copy`). A context not known is not judged. A seat that is not in the crew, or is asleep, yields nothing, and the next rule is asked. |
| `project: {name: seat}` (3) | The project (`--project`, else the repo's directory name) is a name of the map. | Its seat. |
| `kind: {name: seat}` (4) | `--kind` is a name of the map. | Its seat. `--kind review` is the review rule's, not this one's. |
| `review: {first, again, same_family}` (5) | `--kind review` with `--of T-n`. | First review: `first`. Re-review (`--rereview`): the first seat of `again` that is idle, else the first that is down (it is started), else the first that is busy — never the author of T-n, a copy of the author (the author too), nor a seat of the author's model family: there are three families, claude, codex and gemini, and a review goes to a seat of either other one: a Claude author's work to a Codex or a Gemini seat, a Gemini author's to a Claude or a Codex one. The family is the crew file's word on the seat, never its name: the model it names (`model:`, a `--model` in `args:`) when that is of a known family (`claude*`, `opus`, `sonnet`, `haiku`, `fable`, `opusplan`, `opus-*` and the like; `gpt*`, `o1`…`o9*`, `*codex*`; `gemini*`; a `[…]` suffix and a `provider/` prefix are dropped first), else its `runtime:` (`antigravity` is gemini): a `runtime: antigravity` seat on `claude-sonnet-5-5` is of the claude family. A `first` that is the author, of its family, or cannot take work, falls to `again`; a rule with only `first` re-reviews with it. With no seat of the other family that can take it the answer is none (`review of T-14 by dev (claude): no seat of another model family than claude can take it`), never a seat of the author's family; an author that is no seat of the crew has no family to read, and the answer is none too. `same_family: on` (default off) lifts the family bar alone: a seat of the author's family may then review, first review, re-review and the review loop alike (`dev2 (claude) idle, a separate seat of the author's model family (same_family)`), still never the author nor a copy of it, and with none left `no seat but the author and its copies can take it`; `zmina doctor` then warns only of a role the rule names alone. With `auto_review: on` zmina asks this rule itself for every worktree task a role closes (Review): do not make those review tasks yourself. No other rule takes a review from it, whatever `--repo` and `--project` say: with `--kind review --of T-n` the other-crew, continuation, project and kind rules leave the work to this one (the project's owner is most often the author; a `kind: {review: …}` seat is never asked), the pool takes no review when the table has this rule (with no seat here, nobody is named, as zmina's review loop waits), and a busy seat's free seat of the same plan passes over the author, its copies and its family. `zmina route` and the review loop pick the same seat. |
| `pool: {seats, by: limits}` (6) | Always. | See below. |

**The pool** takes the rest of the work by how full the plans are (see Limits; a seat bills the plan of its `runtime:`; a
`runtime: antigravity` seat bills one of agy's two pools by its model's family, `antigravity-gemini` for a Gemini model or
none named, `antigravity-3p` for any other, each a plan of its own read by its weekly window and never held at a share).
A seat whose plan is at its `pinned` share is out of the pool (only work that needs that plan goes there), and so is
one at Claude's `stop` share. Of the others the seat of the plan with the lower share used wins (Claude's 7-day
window against Codex's weekly one and agy's pools' weekly ones: `antigravity-gemini week 20% < claude 7d 41%`), within a plan the seat that can start soonest — idle, then down, then busy — then
the one with fewest open tasks, then the first in the list. When a plan's reading is unknown or stale the plans are
not compared: the pool answers by how soon a seat starts and by fewest open tasks, and says `limits unknown`. A pool
with every seat out yields nothing.

**Seats' state.** A seat is `idle` (up, between turns, holding no task), `busy` (up and working, or holding an
active task, up or down), `down` (no session, holding nothing) or unavailable (asleep, outside zmina, its directory
gone, tmux not answering): an unavailable seat yields nothing and the next rule is asked.

**Busy** is rule 7, applied to every seat a rule picks. `busy: copy-or-pool` (the default) gives a busy seat's work to
a copy of its role that is idle, else to a new copy (`dev#2`, the lowest free number; never the dispatcher's), else to
a free seat of the same plan from the first `pool:` (idle, then down). `busy: pool` makes no copies: the pool only.
With none of those the seat keeps it and the task queues behind its work, said so. A copy is advice: starting one
stays the owner's call, as in For the dispatcher.

**Instances.** A role with `instances: N` (1 to 9, counting the role itself; `keep: manual`; never the dispatcher) is a
set of instances, `dev` and `dev#2` … `dev#N`, one task to a session, each started fresh. Its name is any of them: a rule that
picks it (a `pool: {seats: [dev]}` is the usual one for code work; with `dev` asleep or broken the rule sees its first instance
that can work), a continuation of a task one of them did, and `zmina task new dev …` by hand all take an instance that is free,
by the same pick: idle and holding nothing, else down (`dev is down: a free instance of dev`), else a new copy, the lowest free
number up to N (`no instance of dev is free: a new one, dev#3 (3 of 6)`, action `copy`), else, all N taken, the least loaded
one (fewest tasks, then the lowest number: `all 6 instances of dev are taken: it queues at the least loaded, dev#2 (busy on
T-4)`), where the task queues, and the dispatcher gets one line (`T-9 queues at dev#2: every instance of dev is busy
(instances: 6)`; not when the dispatcher made it). The busy policy and `fresh_over` do not apply to it. A task that queues at
an instance is recorded for it and not handed while the instance holds another or has closed one and goes down (stderr:
`T-9 queues behind T-4 on dev#2: it is handed in a fresh session once T-4 is done and dev#2 is down`): it never lands in a
conversation of another task: every start, restart (by hand, `restart_done`, the context restart) and rotation of an
instance hands its session one task, the one it works (handed to it last), else the oldest queued, and the rest keep no
packet and no delivery until a session of their own. `zmina task new 'dev#3' …` naming an instance that holds a task, or has closed one and is going
down, is refused (`name dev, and a free instance takes it`). An instance that closed its task (done, dropped, parked) and
holds no task handed to its session (or resumed on its conversation) goes down at the next beat that finds it at its empty input line, nothing queued for it
and no terminal attached: no `release_idle_minutes` wait, no `restart_done` (`dev#2: down after T-7: its next task goes to a
fresh instance`, event `instance-down`); the down is zmina's own, not held. A beat whose ledger read leaves out a task file
that does not read puts no instance down: that file may be the task the instance works. Until then it is busy for the routes (`done with
T-7: goes down for a fresh instance`, idle or still in the turn that closed it), and work queued at it waits for its next
session. Once it is down with a task queued at it, `reconcile: assign` starts it on the most valuable (urgent, normal, background: Limits, Class), the oldest of it, at once, in that task's worktree
and on a fresh conversation (`dev#2: started on T-9, queued at it`, event `instance-next`); without the key it stays down
holding it, `reconcile: restart` starts it so on a later beat, and the dispatcher hears of a task it has not taken with the
`up --task` that starts it. An instance that holds a task while down (never started on it, or gone) is busy too, and is kept,
not forgotten, while it holds one. A closed task reopened (`zmina task set T-n open`, or a reject of its review) stays with its
instance while that is down holding no other task, or still up on the task's conversation; else it goes to an instance that is
down, or a new one, never an idle one (its conversation is another task's), and that start resumes the task's conversation
(`up --task` takes it on any instance). With every instance idle in another conversation (`instances: 1` and the role up, say)
it waits at the first, recorded and not handed, and the dispatcher hears it once (`T-5 waits at dev, idle in another
conversation: dev goes down at its prompt and resumes T-5 in its own; …`): that instance goes down at its empty prompt as one
done with its task does (`dev: down to start T-5, queued at it, in a session of its own`), and starts on it as above. A limit stands:
a task reopened at an instance that has closed a newer task since is not told to the dispatcher; the instance may go down
holding it with no word, and the task shows open in `task ls`. The feature is opt-in, and the limit stands until a notice is
built that survives a refused queue, a later start and the generic down, has-not-taken note. With `reconcile: restart` an instance that died holding an open task is started again
on it, in the task's conversation (the one it was working, else the oldest queued), one task handed; it is forgotten once it
holds none. Without the key a role, its copies (`--as N`) and the busy policy are as before. No field of `state.json` or of a
task was added; an older zmina warns of the key and runs the role as an ordinary one.

**Old names.** A role with `was: [<old>, …]` keeps the names it had: a role that took another's place (two seats made one)
carries what was kept under them. Each old name is written as a role name is, is no role of the crew, no other role's old
name and not the role's own; any other is a load error naming it. Then, on every node: a task whose role is an old name
(or an instance of one, `old#2`) shows and counts as the role's (`role#2`) and is saved so the next time it is written,
and so is a conversation of a task kept under an old name (`up --task` continues it); a question addressed to an old name
or asked by one is the role's (its list, `todo ls --to` by either name, its answer and lift, the asker told), saved so too,
who recorded it kept as it was; an alarm set for an old name (a sleep, a reminder) is the role's (it wakes the role, `down
--until` and the list read it as the role's), saved so the next time it is written; `zmina send <old>`, `zmina task new <old> …`, `zmina up <old>` and a line from another node to the old name reach the role;
what the state keeps under an old name (its failed lines, its last conversation, the acks it waits on) is read as the
role's and saved so by the next command that takes the lock; that command queues the old name's queued lines for the role,
behind its own, each with the writer and task its old card had, and renames its rotation records to the role's (joined
after the role's own when it has some), said in the log as `was`. What the old name had in flight is settled first, while
its session is gone, as an ended session's is: a post it never showed goes back to its queue (so to the role's), a typed
line that may have landed is kept failed, needing attention. A Codex post is looked up in the old name's own bridge inbox
(the session its last start ran under, else `<prefix><old>`): one its bridge took is done, one still waiting there is
taken out and goes back, so no bridge runs it twice; with its session still up, its posts join the role's and its
typed line is kept failed. The old name's other delivery files are not moved (a
card is made for one name) and go with retention, as a removed role's do; a look before that command shows the old
name's queued lines nowhere. So the role's next start on no task's conversation (`up <role>`, whatever `resume` says)
resumes the old name's last conversation; when the role has one of its own here too, the one started last is resumed.
The conversation so carried is marked in `delivery/<role>.carried`, which that start removes; the starts after it follow
`resume`.
A session still running under the old name is not stopped: stop it before the file says `was:`; `zmina doctor` warns of one it
finds on the crew's tmux server (`<session>: a session of <old>, now an old name of <role> (was:), still runs: … stop it by
hand (tmux -L <socket> attach -t '=<session>', end it there)`: `zmina attach` takes a role, and the old name is none), and the in-turn context check reads a task kept under an old name as the role's. A crew file without the
key is read as before; no field of `state.json` or of a task was added. `zmina seat set` does not write the key;
`zmina seat merge` does.

**`route_override`** is `optional` (the default) or `required`: whether a role picked by hand against the routes has to say
why, with `--because` (below).

**`zmina route [<asked...>]`** says which seat takes a piece of work. It reads the crew file, the seats and the plans'
limits and changes nothing: no state lock, no task, no event. What the work is comes from flags, never from parsing
the owner's words:

| Flag | The work |
|---|---|
| `--repo <name or path>` | The repository it is in (a name is a directory under the crew's dir). Rule 0 compares it; rule 3 takes its directory name as the project. |
| `--project <name>` | The project it is for (rule 3). |
| `--kind <kind>` | Design, film, code, review ... a name the `kind:` rule knows (rule 4); `review` is rule 5's. |
| `--after T-n` | It goes on from that task (rule 2). |
| `--of T-n` | With `--kind review`: the task under review; `--kind review` needs it or `--branch`, and no other kind takes it. |
| `--rereview` | With `--kind review`: a review after the first. |
| `--branch <b>` | With `--kind review`: a review of a whole branch at its head now, instead of one task (Tasks, `task new --kind review --branch`). No author is known: rule 5 gives no seat (`--explain` shows it declining, `a review needs --of`), and the kind, project and pool rules answer it. |
| `--explain` | Every rule asked, in order, a row each (number, name, `yes` or `no`, why), then the answer. |
| `--json` | The answer as JSON (below); with `--explain` also the rules asked as `explain`. |

`<asked...>` is only text for the command lines printed under the answer. The answer is one line, the seat, the rule
and why, then the commands that carry it out:

```
dev2 · rule 6 pool by limits: claude 7d 41% < codex week 50%; dev is busy on T-12
  zmina task new dev2 --repo ~/work/site --worktree --title '…' 'fix the login form'
  dev2 is down: then  zmina up dev2 --task T-<n>
```

```
tell box/acme · rule 0 other crew: repo under acme-lg
  zmina tell box/acme 'add a settle button'
```

```
codex-dev · rule 5 review: re-review, T-14 by dev (claude); codex-dev (codex) idle, not the author's model family
```

```
no rule matched: kind movie has no seat in routes (design, film): pick by hand
```

- **`action`** is what to do with it: `task` (record the task for the seat, which is up), `up+task` (the seat is down:
  record the task, then start it on it, the second line), `copy` (a copy such as `dev#2` takes it: record the task for
  the copy, then `zmina up dev --as 2 --task T-<n>`), `tell` (the work is another crew's: `zmina tell`, never a task
  here) and `none`. `--json` is `{"to", "action", "rule", "name", "why", "alternatives": [{"to", "why"}], "limits":
  {"claude", "codex"}, "stale"}`: `rule` is the rule's number (0, 2 to 6; `null` for `none`, since rule 0 is a rule),
  `alternatives` the other seats the rule looked at with why each was not picked, `limits` the 7-day and weekly shares
  in whole percent (`null` for a reading that is unknown or stale) and `stale` true when either is.
- **Exit status**: 0 with an answer, 2 when no rule matched (the line says why, `pick by hand`) or the crew file has no
  `routes:` (`no routes in the crew file`), 1 for a bad flag or an unknown task.
- **Same inputs, same answer.** Ties are broken by the order of the lists in the crew file, never by chance.
- **The printed commands** carry `--crew` or `--config` when this run was given one. A `--repo` gets `--worktree`
  unless the work goes on from a task or reviews one; a review's gets `--kind review --of T-n` (and `--rereview`), so that
  `task new` asks rule 5 as `route` did and agrees, whatever `--project` says, and a branch review's `--kind review --branch
  <b>`; the title is yours to write.

**Tasks and the routes.** `zmina task new --route …` leaves the role out and lets the routes pick it; the line it prints
says the rule (`T-15 · dev2 (rule 6: claude 7d 41% < codex week 50%)`), so the dispatcher does not have to name it in
its reply. `zmina task new <role> …` picks by hand, and while the crew file has routes the routes are asked all the
same, with the same flags (`--repo`, `--project`, `--kind`, `--after`, `--of`, `--rereview`, `--branch`):

```
$ zmina task new dev3 --because "alex named it" --kind code --repo ~/work/site "fix the login form"
T-15 · dev3 (route said dev2, rule 6; override: alex named it)
```

- **The line** after the role says `(rule 6: …)` when the routes picked it, `(rule 6, as the routes say)` when the hand
  agreed, `(route said dev2, rule 6)` when it did not (`; override: <why>` with `--because`), and nothing when no rule
  matched. The first line stays `T-<n> · <role>`.
- **A seat outside the pool**, picked by hand with no `--kind`, is not a pick against the pool: the pool shares work
  among its own seats and has no word on a specialist. The line says which rule names the seat (`designer is rule 4
  kind design's seat; the kind of work was not said, so the pool has no word on it`) or that none does; the task keeps
  no `route`, the event has no `rule` or `route_said`, and `route_override: required` asks for no reason. Say the
  kind (`--kind design`, or `--route`) and the rule answers itself.
- **`--because "<why>"`** is optional by default, so a shadow period shows where the table and the hand differ before
  anyone is made to explain. With `route_override: required` a pick that differs from what the routes name is refused,
  and no task is made, until it says why; a pick the routes agree with, a pick when no rule matched and `--route` need no
  reason. `--because` with `--route` is an error: the routes picked. Without `routes:` it is ignored.
- **One `route` event** is logged for every `task new` made while the crew file has routes, with `--route` or without:
  `{"event": "route", "task": "T-15", "role": "dev3", "picked": "dev3", "rule": 6, "route_said": "dev2", "because": "alex
  named it"}` (`rule` and `route_said` are left out when no rule matched; `route_said` may be a `<node>/<crew>`). It is
  the shadow log: `zmina log --json` over a week shows which rule loses. A crew file without `routes:` logs none.
- **The task keeps** `route: {"rule": 6, "name": "pool by limits", "why": "…"}` in its file, and `said` (the seat the
  routes named) and `override` (the `--because`) when it went to another seat. `zmina task show` prints it as `route:`.
  Absent when the crew had no routes or no rule matched; a task file without it reads as before.

**The crew file is checked** (`zmina doctor`, every command that loads it): an unknown rule kind, a rule that is not
one key, a key a rule does not have, a role no seat exists for (a copy is no seat of a rule), an empty or missing
pool, a `tell` that is not `<node>/<crew>`, a `fresh_over` outside 1 to 100, a `busy` or `route_override` value that is
not one of the two are errors that name the rule and its line, and the crew does not load. A role a rule names cannot
be removed with `zmina seat rm` while it does.

