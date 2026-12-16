## Works — outcomes the owner receives

A **work** is an outcome the owner receives: a released version, a sent letter, a finished document. Its **steps** are tasks
that name it (`task new --work W-3`, or `work add`), one role each; its **parts** are other works that name it as their
parent (`work new --parent W-3`, `work part`), in this crew or another (`<crew>/W-3`, `<node>/<crew>/W-3`). One file per work
in `works/W-<n>.json` beside `tasks/`, numbered and written as tasks are (a new one never replaces a file; one that does not
read is named and left out). A task file without `works` reads as before: a task of no work.

What a work says is kept (title, why, the done check, its parents, what it waits on, a now line); what it **is** now is worked
out from its steps and parts with no model:

- `waiting` on the owner while a step waits on him (its note is the question), on a role or person while a step waits on them
  and none goes, on what `work wait` set (the owner, an answer from `outside` with its follow-up date, another `work`, a `date`
  until it comes), on `later` when its only steps left are parked; a part's wait when every part left waits;
- `going` while a step is open or a part goes; a step closed as done whose review is due and not made yet still goes (its
  review task, which the loop makes a step of the same works, is the next step);
- **ready** when the promised delivery is evidenced and every step and part is done or dropped and at least one step of its own is done (the last one hands the
  result to the owner: a release, an install, a letter sent): zmina's sweep closes it as done. A work whose parts are done and
  that has no step of its own done goes on, saying its last step is to come; it is closed by that step, or by hand. A work with
  no step yet goes, and says it waits for its first step.

A role closes a step of a work as done only with its **handoff**: the task's result (`task result`, or `task done --result`:
what was done, what was checked, what is left, where the result is), so the work's page says what happened. A review closes
with its verdict and a verify with its findings; the owner's hand, the dispatcher and zmina close a step without one;
`--force` closes it anyway.

Choose the evidence for **automatic completion** with `work new … --delivery <kind>` or
`work set W-3 --delivery <kind>`. The done check is the human-readable goal. Select the corresponding requirement
when filing a work. The beat does not guess it from prose.

- `auto` (default, including existing works) follows the steps. When the crew's merge loop has an accepted revision
  to integrate, wait for that revision on main. A failed gate invalidates an automatic completion for that revision.
  The affected work and its automatically closed local parents reopen. A deliberate manual close stands.
- `merge` needs at least one branch-bearing author step. Each such completed step must have reached its target line.
  The beat checks the landing against the branch, including rebases, stacked branches and recorded squashes.
- `artifact` needs a saved author result with a nonempty `artifacts` field. Use it for a draft or a file. This checks
  the saved reference. Verify access to the actual output separately.
- `out` needs the record of a delivery made on the owner's approval (`work out`). An answer alone leaves the work
  waiting. After reopening, record a fresh delivery on an unused approval.

While evidence is missing, `work show` says what delivery is outstanding. An explicit `work done` records a manual
close. The beat keeps the task IDs and result revisions of completed steps in `closed.proof` in `work show --json`.
A result for a top-level work appears under **Todo → Results** and in `todo ls`. Each author's handoff is listed
separately from review verdicts. Long notices are abbreviated. Open the full revisions with the listed
`zmina task result T-n --revision <hash> --full` commands or find their IDs in `work show W-n --json`. A retry of the same close cannot add another result. Reopening retires an open
completion notice while preserving owner decisions and answers.

A decision for the owner about a work (`todo add --decide --work W-3`, or `--task` of a step of one work) holds the work waiting on him
until he answers. The ticker's **work beat** (each beat, on a node that runs the crew) moves the works with no model:

- a ready work closes automatically. A work with no local parent gets a quiet result with the done check and its handoffs.
- a date waited on that came is cleared, and the work goes on; so is a wait on another work of this crew (`work wait W-1
  work --what W-2`) once that one is done or dropped, and the dispatcher hears of it. Local targets must exist. A wait or
  parent link that would create a local cycle is refused with its path. Remote references stay distinct.
- a step parked as an item of the later list (`later`) whose item is closed — done, dropped (by `later done`/`drop`, or the
  owner's answer on his todo), or taken as a task (`later take`, which makes the new task a step of the same works) — is
  dropped (`L-n it was parked as was …`), so the work waits on it no more; the dispatcher hears which work, what became of
  the item, and, for a work with no other step at work, that it closes as done by the steps it has done (reopen it if the
  item was needed), or, with none done, to give it a step or close it. A step parked on a work that is closed, or whose item a
  move took to another node, stays as it is;
- a work **idle** for longer than the crew file's `work_idle_after` (default 2h; `off`: never) — no step at work or waiting, no
  part open, nothing waited on: no step yet, or its parts done and its own last step not made — is told to the dispatcher
  (`W-3 "…" has had no step at work since …`), once for each such stretch (a new step or part starts the next; a reopen too);
  so is a work with every step done that only its own wait holds open that long (a wait on a work of another crew, or on one
  that stays open: `… has every step done and stays open only because it waits on …`);
- an answer from outside not come by its `--until` gets a **reminder step** for the role of the work's latest step (it drafts
  the reminder and puts it to the owner as a decision of the work; it goes out only with his yes), and a new follow-up date
  (the wait's length, at least a day); after 2 reminders, or with no role to draft one, the work goes to the owner;
- a work past its `--budget` (what its steps cost, read every 30 min) goes to the owner, once;
- the last review round that did not agree puts each work of the task before the owner;
- a work with nothing moving for 3 days (no step made or changed, nothing said of it, not waiting on anything) goes to the
  owner, once for each stall. Work whose only unfinished steps and parts are parked stays in Later. Dated waits, outside
  follow-ups and explicit questions still apply. Every work that turns stuck in one beat goes in **one** question, a look for his digest (never
  his phone at once), listing each (id, title, how long, what it waits on or is at), with `Keep all` (the recommendation,
  which a lapse takes) and `Drop all`; an answer by id (`drop W-3 W-5`, `drop all except W-2`, `keep W-2, drop the rest`,
  `keep all but W-3`) drops those and keeps the rest. zmina drops what the answer names itself, and only on these forms: any
  other word (`not`, `no`, `please`), order or id drops nothing and reaches the dispatcher, as every answer does. The question
  does not hold the works waiting; a work it lists is asked of again only once it has moved and stood still again.

Going to the owner otherwise is a decision in `todo` that names the work, which holds it waiting on him (a decide: a work
past its budget is money; no answer from outside, or a review that did not agree, is one work at a time).

A work zmina files by itself with no step (the one `work ownerless --adopt` files to keep the branches and worktrees it could
not place) is told to the dispatcher when it is made, to give it a step or close it.

The cockpit's **board** (`zmina ui`) shows each work no other work holds as one card, its steps and parts folded in it: at
work while a role is at one of its steps, queued otherwise (with what it waits on), done today once closed; while it or a
part waits on the owner it is on **Todo** (`#view=todo`) instead. A task of no work and an ask of no work are cards
of their own as before. A work's card opens its page: what changes, why, the done check, the now line; what it asks of the
owner, answered there (yes, an offered answer, or his words); the works it is made of, each opening its own page, those of
other crews and nodes too; every step in order with when it started and ended, the role, how long, what it cost and what it
handed over; the totals of the whole tree. The board says each in its plain text (Plain text, below). Works of every node come with
the nodes' snapshots; a page of another node's work is read from that node. **Todo** shows what waits on the owner one
card at a time, in the middle of the page: the question plainly with its answers, More context (a small model says it at
more length in his language, counted in the plain text's daily spend), the next card once one is answered; ← and → move
between them, and a card goes to the session by its button or by dragging it there. The organization last chosen is
kept in the browser.

A role at work on a step closes it with its handoff (`task result`, then `task done`); a follow-up it files lands in the
same work; it files a new work only for an outcome the owner did not ask for yet, as a part (`--parent`) when it serves
this one. A role that reads the outside (a letter, an invoice that comes each month, a schedule's prompt) files what
comes in as a work with its first step: `work new … --step <role> --asked "<what to do>"`.

`zmina work new … --step <role> --asked "<text>"` files the work with its first step for that role (handed out as `task
new` does); `--plan <role>` makes the first step a plan: find what is wrong or make the plan, file each outcome as a part,
and put the list to the owner to trim. `zmina work backfill` puts the open tasks of no work into works (a task with its
reviews, their verifies and after-merge tasks is one) and prints the plan; `--apply` files it, `--all` takes closed tasks
too. Tasks that only name one another become works of their own, and a look tells the owner which may be one.

**Every branch and worktree has an owner.** A step's own branch and worktree are on its task. One made outside a task is
owned by a work, listed in its file as `adopted: [{repo, branch, worktree, how, from, by, at}]` (optional; an older zmina
drops it) and in `work show` under `owns`: `zmina task land --into <branch>` makes the works of the task it landed own the
integration branch (`how: land`, `from` the task); `zmina work adopt W-n --branch <name> [--repo <dir>]` or `--worktree <dir>`
adopts one by hand (`how: hand`: the lead's `next-*`, a `ui/*` branch, an agent's worktree, a branch made by hand), and takes
it off a work the pass below put it in. `zmina work ownerless` lists, for every repository the crew's tasks name, each branch
and worktree no task and no work owns (never the main line, the main checkout's branch, a task's base, a `zmina-preserve/`
copy), with its head, where its work stands against main as the landing record judges it (`in main (merge)`, `in main
(patch)`, `3 commits not in main`) and the work it would go to: sure when every task its name names (`next-t-12`) or that
landed in it is a step of a work here (`→ W-5 (its name names T-12)`), else `→ unsure: …`. `--adopt` gives the sure ones
their works and keeps the unsure in one work filed for them (`Branches and worktrees made outside tasks are each in their own
work, or removed`; an open one an earlier pass filed is reused), with one check for the owner on that work listing them;
nothing is removed. `--json` prints the list. Detached merge gate worktrees and check runner slots
(`…/remote-verify/run-<n>`) stay off the list. Git's prunable checkouts stay off it too. A surviving branch is
considered on its own. The daily sweep (`worktree_gc: daily`) tells the dispatcher of new ownerless ones once, in one
note: `worktree sweep: 2 new branches and worktrees no work owns: …`.

`work show` checks the selected work's adoptions on its own node before printing it, including with `--json`. The daily
sweep checks every open work. Both remove ownership records for deleted branches, missing or prunable worktrees and
missing repository directories. A surviving branch stays owned when its worktree goes. An unreadable repository keeps
all its records. Detached gate worktrees and check runner slots from an earlier `--adopt` pass (`how: pile`) are released
even while present. Explicit adoption by hand takes precedence, including on the same work. This cleanup leaves Git
and checkout files untouched. Each removal is logged, for example `dropped branch next in <repo> (land: T-4): gone
from its repository`. `work show` reports the count on stderr.

**Nothing goes outside without the owner's yes**: a letter sent, a version published, a payment. The role asks him first
(`zmina todo add --decide --work W-n --rec "<send it>" "<what goes out, to whom>"`), sends only once he said yes, and
records it: `zmina work out W-n --what "<what>" --to "<whom>" --yes A-n`. It is refused unless A-n is about the work (or
one of its steps), answered yes or in his words by the owner himself (his hand, the cockpit, a plugin in his voice; never a
role), and not the yes of something that went out already. `work show` and the work's page list what went out, when, to
whom, on which yes.

**A work closed as done takes its branches and worktrees with it** (the work beat's close, or `work done`), in a crew
that collects worktrees (`worktree_gc: daily`; off or unset, they stay as before): each of its
steps' branches goes once its landing is recorded on the task (`reached`, which survives a rebase, a stack and a batch;
never ancestry) and its worktree is clean; the branch goes with `-D`, the worktree only clean. One stays, with why: its
step is still open, its check after merge has not seen the merge or its review is under way (as the sweep holds them),
its work did not land, its worktree has changes, or another live branch or open batch builds on it (a
task's branch whose base it is, or, while its head is not in main, any branch that holds its head and has work of its
own past it; a batch an accept record took in at the head it has is not open). What stayed is looked at again each hour
for 14 days after the close, so one kept for the branch built on it goes once that one is gone; the daily sweep has the
rest. The removal runs outside the state lock, each branch under the lock alone, each an event (`worktree removed`), and
the work keeps the record (`trees`): `work show` and the work's page list what went and what stayed and why. A reopen
clears it; a dropped work keeps its branches.

A task filed with no work becomes a work of its own (`task new` makes one from its text): what the owner sees and receives
is works. Not wrapped: `--work -`, loop work and reviews. So a role closes every step with its handoff (`task result`
first, or `task done --result`); `task done --note` alone is refused for a step.

**The session** is the board's right column: the owner's own interactive Claude Code sessions, run by `zmina ui` in
tmux (socket `zmina-ui`). Session 1 is `ui` in `~/.zmina/ui-seat` (its brief in CLAUDE.md there; `ZMINA_SEAT=ui`); «+» in
the column's head opens one more, session n is `ui-<n>` in `~/.zmina/ui-seat/s<n>` (it reads the same brief a folder up,
and Claude Code's trust in that folder holds for it), up to 9; each is a tab of the column. Which are open is kept in
`seats.json` there (`GET api/seats`, `POST api/seats` opens one on a new conversation, `POST api/seats/close {"n": 2}` ends
one; the last stays; `api/seat/connect?n=2`, `api/seat/file?n=2`). Each continues its last conversation when it is started
again, always takes remote control (`zmina-ui`, `zmina-ui-2` in the phone's list), and keeps running when the column
closes, another tab is in front or the page goes. He clears the board and
changes works and tasks there; it talks to the roles through zmina. A card dragged onto it, or the open work's chip,
types `[W-n · <crew>] «<title>»` (the title cut at a word with … past 80 characters); a file dropped on it is kept in `files/` and its path typed. No ticker hands it work.
It knows what the owner looks at: each board page says what it shows (`POST api/seat/view`: the view, the organization,
the open card and its open parts, the Todo card in front of him, the cards in sight in each column, the text he selected,
his last steps) on every change and every 25 seconds while in front, kept one record a page in `view.json` there; the
seat's UserPromptSubmit hook (`zmina _seat-screen`, given by `--settings` at its start) puts the page he used last, of
those still open, before each of his messages as an `<owner-screen>` block. Where he is goes every time; what is in
sight, the selection and his steps only when they changed since the conversation was last told. A page closed or quiet
for 75 seconds is said so. A seat started by an older zmina has no hook until it is started again.
It is not the owner: it never answers an ask `--from hand` or `--from ui`, and his yes to something going outside is his
own tap on the work's page. The one-shot talker it replaced (`api/talk`) is still served; the board no longer uses it.

**Branches.** `work show` (and the work's page data, `branches`) lists each branch and worktree its steps made: the step and
role that made it, its repository, branch, worktree and head, and its state: `landed` while the step's landing record
(`reached` in `task show`) covers the branch (where, at which commit, how zmina knows, who recorded it), `live` while the step
is open, `kept` while an open task's branch builds on it (which), `removed` when the branch is gone and nothing records it
landed, else `unlanded`. Landing is read from the record, never from ancestry; a branch that went on past its record is not
landed for the work after it (`went on past its landing at …`). The worktree is named, or said `removed`.

A step filed by a role (`$ZMINA_ROLE`) that holds one active task with works is a step of those works too, unless `--work`
names others or `-`; the dispatcher's and the owner's are steps of nothing unless they say. A review, a verify of a review and
the task a failed check after merge makes are steps of the works of the task they are of.

| Command | Does |
|---|---|
| `zmina work new --title "<what changes>" --why "<why, who asked>" --done-when "<check>" [--delivery <kind>] [--parent <ref>]... [--project p] [--budget $] [--lang ru] [--as-is] [--json]` | file a work; prints `W-3 · <title>`. Refused without a title, a why or a done check, with a field of more than one line, a title over 120 characters, or one that names the doing (`review`, `audit`, `investigate`, `check`, `проверка` …) or starts with an id, a branch or a path: say what changes for the owner, the doing is the steps. `--as-is` keeps the owner's own words. A parent here must exist and not make a loop. |
| `zmina work ls [<node>/<crew>] [--all] [--top] [--json]` | open works (`--all`: closed too; `--top`: no part of another work of this crew): id, state, steps done/all, parts done/all, age, title, now line. |
| `zmina work show [<node>/<crew>] <id> [--json]` | one work: title, why, done check, now line, what it waits on, its parents, budget, since when; the branches and worktrees it adopted (`owns`); its parts and its steps; its branches (below), and once it closed as done what its close did with each (`branches (on its close)`). |
| `zmina work add <work> <task>... [--remove]` | make tasks steps of a work (any reference; a local one must exist), or take them out. |
| `zmina work part <work> <parent> [--remove]` | make a work a part of another, or not. |
| `zmina work set <id> [--title] [--why] [--done-when] [--delivery <kind>] [--project] [--budget] [--now "<line>"] [--as-is]` | change what it says. `--now` is the now line: what is happening and what comes next; it stands until a step changes after it. |
| `zmina work wait <id> owner\|outside\|work\|date [--what "<who or W-n>"] [--until <date or 3d>]` / `work wait <id> -` | what the work waits on; `outside` and `date` need `--until` (an answer from outside: when to follow up). `-` clears it. |
| `zmina work done <id> [--note]` / `work drop <id> [--note]` / `work reopen <id>` | close it as done (the owner has the result) or dropped, or open it again. Done removes its steps' landed, clean branches and worktrees at once and prints `W-n branches: …`. |
| `zmina work done <node>/<crew>/W-n [--note] [--yes A-n]` / `work drop …` / `work reopen <node>/<crew>/W-n [--yes A-n]` (or `<node>/<crew> W-n`) | the same on a work of another node's crew: a request the owner's key signs, over the mesh session to that node (never a zmina command line there); that node checks it, writes the work and its `work` event with who asked and from where (`done, by the owner from acme-mac (seat ui)`), and signs a receipt. Prints `acme-box/ops/W-3 · done · <title> (receipt from acme-box)` (`done already`: it was, a retry is safe) and logs `work-far` here. This node's own name, or `<crew>/W-n` of a crew here, is the local verb. Only on the owner's node, and only from his own console (a plain terminal, the cockpit seat: no `$ZMINA_ROLE`, no `$ZMINA_CREW`) or with `--yes A-n`: an ask of the caller's own crew about that work (`todo add --decide --work acme-box/ops/W-3`, or of a step of it), answered yes or in words by the owner himself (not by a role, not entered by a session of another crew), and not spent: one yes, one write. Each refusal comes before anything is sent and says why. No receipt (the link died): `sent to acme-box, no receipt: see zmina work show acme-box/ops W-3; running it again is safe`. A node that takes no work writes over the mesh is named (`update zmina there`). |
| `zmina work new … --review off\|1-5` / `work set <id> --review off\|1-5\|crew` | how its steps are reviewed: not at all, or at most that many rounds (never more than `auto_review`'s); default the crew file's. The fewest any of a step's works allows counts. |
| `zmina work out <id> --what "<what>" --to "<whom>" --yes <A-n>` | record what went outside for the work, on the owner's yes (above). |
| `zmina work adopt <id> --branch <name> [--repo <dir>]` / `work adopt <id> --worktree <dir>` | the work owns a branch or worktree made outside its steps (above). Refused: both or neither flag, a branch the repository lacks, `main`, the main checkout, a directory git lists as no worktree. Prints `W-3 adopted branch ui/board in <repo>`, and `W-9 let go of it` for a work the pass had put it in; `owns … already` when it does. |
| `zmina work ownerless [--adopt] [--json]` | the branches and worktrees no task and no work owns, by repository, each with where its work stands and the work it would go to; `--adopt` adopts them (above). |
| `zmina todo add --work <id> …` | an ask about the work (default: the work of `--task` when it is a step of one): the work waits on the owner until it is answered. A work of another node, `<node>/<crew>/W-n`, is taken as written: the ask a role's `work done <node>/<crew>/W-n --yes A-n` needs. |

