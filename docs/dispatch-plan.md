# Dispatch: plan

Status marks: `[ ]` not started, `[~]` in progress, `[x]` done on the branch. Nothing is released until the owner
says so. The log at the end says what landed when.

## Why

The dispatcher's job is small: give work to a seat, keep seats alive, ask the owner what only he can answer. Today it
is a model session per crew per machine, and most of what it does is not that job.

One client organization, one week (two crews, each on the laptop and a server: four dispatcher sessions, all Claude):

- about 900 events by the four dispatchers, about $57 API-equivalent;
- about 400 were acks of zmina's own notices;
- about 250 were lines relayed between the laptop and the server, dispatcher to dispatcher, because the role files
  said only the dispatcher may talk across machines;
- about 45 questions to the owner: a third asked him to confirm here a word he had given in another chat or on the
  other machine, a third were zmina's and the server's own housekeeping (a login about to expire, a reboot, hooks
  stale after an update, a branch to merge), a third were real decisions;
- the real work: 7 tasks filed, about 20 seats started or stopped, and a few changes to the crew's seats, which are
  not the dispatcher's to make.

The built-in dispatcher (`runtime: pass`) already answers a batch with one fresh model run and keeps its ladder and
budget in code. It knows only general rules: the crew's own rules sit in long role files it does not read, and the
owner cannot see what it follows.

## Principles

1. **Rules are data.** A crew's dispatch rules are written in its crew file, in git, a line each, and shown on the
   UI. Code applies them; a model runs only for what no rule covers.
2. **One dispatcher acts for an organization**, on its home node; another node takes over only while home cannot be
   reached.
3. **Nothing is relayed.** A role writes to the role it means; zmina carries the line or the task to the node the
   seat runs on.
4. **The owner's word is given once** and seen on every node of the organization.
5. **The dispatcher does not change the crew.** Seats, keys and role files change by the owner's word, through the UI
   seat or the crew's own consultant seat.
6. **zmina's own housekeeping does not go through the dispatcher.** It goes to whoever fixes it, or zmina fixes it.

## 1. Dispatch rules in the crew file

A `dispatch:` block, one per crew. `routes:` stays where it is and is shown with it.

```yaml
dispatch:
  orders:                      # when this happens, do that: applied by code, no model
    - id: call-summaries
      when: {watch: calls}
      do: {task: sales-lead, title: "Summary of {subject}", once_per: url}
      why: the owner, 30 Nov
    - id: nudge-idle
      when: {idle: 30m, holds_task: true}
      do: {tell: "{role}, you hold {task} and are idle: go on, or say what you wait for"}
  notes:                       # what the model reads for anything no order covers, a sentence each
    - Work that fits no seat goes to the office consultant, and a line to the owner's list.
  limits: {nudges: 2, owner_questions: 4, window: 4h, budget: 10}
```

- [x] 1. (Done as `watch:`, `notice:` with `role:`, and `from:`, each narrowed by `has:`; a task with no move and a zmina
  alarm are not events yet.) The events an order can name, a closed list: a watch's note, a role idle holding a task, a role busy past a
  time, a role ended, a task with no move for a time, a question from a role, a line from another crew, a zmina
  alarm. Each with the fields its `do:` may use (`{role}`, `{task}`, `{subject}`, `{url}`).
- [x] 2. The steps, a closed list: `task` (to a seat, or `route: <kind>`), `tell`, `restart`, `owner` (the owner's
  todo), `none` (seen, nothing to do). `once_per:` keeps a step from being taken twice for the same subject.
  The ladder and the limits hold for every step, an order's too.
- [x] 3. The crew file check: an order that names no known event, an unknown seat, a field its event does not have,
  or two orders on the same event that can both match, is refused with the line that says why.
- [x] 4. The pass applies orders first, in code. What is left goes to the model run with routes, orders, notes and
  limits in its prompt; it no longer runs on general rules alone.
- [x] 5. Every step is logged with what decided it: the order's id, or `model` with its one-line reason.
- [x] 6. The skill and the crew file reference describe the block, with the example above.

## 2. The rules and the day on the UI

- [x] 7. (Done per D-26 as the dispatcher's own page in People, one crew at a time, not a view of its own.) A "Dispatch" view of an organization: for each crew, where work goes (routes as a table), the orders (when,
  do, why, how often each fired this week), the notes, the limits.
- [x] 8. Under it, the day: each step with the order or the model's line that took it, and what the model runs cost.
- [x] 9. In the owner's language: the rules are said plainly once for each version of the crew file (as works are),
  never translated on each look. (Done: a small model, in the background, once for each crew-file sum and language, in the plain text's spend and cap; the English is the text's tooltip.)
- [x] 10. Changing a rule: the owner tells the UI seat; it edits the crew file, shows the diff, and commits on his
  yes. The page is read-only.

## 3. One dispatcher for an organization

- [~] 11. The organization's home node (`home` in its declaration) runs the active dispatcher. Every node sends what
  is for dispatch (its signals and notes) to it over the mesh, as organization lines. (Done for the built-in dispatcher:
  one per member crew, on home; the seat on another node keeps, acks and hands what it is given to home as a typed body
  of the crew, `dispatch`, and home notes it under its source there, `dev@beta`. Remains: a restart of a seat on another
  node and a hand-over of a task held there are not carried, so home refuses them; a watch's note from another node is
  not acked there by home's order.)
- [x] 12. Takeover: a node that has not reached home for a set time (5 minutes) handles its own signals with the same
  rules, acting only on its own seats. When home answers again it hands back and sends home what it did, as info.
- [x] 13. Never two acting on one seat: a standby node acts on the seats placed on it only; a step about a seat on
  another node is taken only by the active one.
- [x] 14. The ladder, the owner-question count and the budget are the active node's; a standby keeps its own for the
  time it acts and sends them home with the hand-back.
- [x] 15. A crew in no organization keeps a dispatcher of its own on its node, as today.
- [x] 16. `zmina ls` and the UI say which node dispatches now, and since when.

## 4. No relays

- [~] 17. `zmina send`, `tell` and `task new` to a seat placed on another node of the crew or the organization reach
  it, on every path (a queued line, a task, an answer to a question). A test for each. (Remains: the owner's answer to an asker
  placed on another node is reported with a `zmina attach` command, not carried across; tasks between crews are not carried.)
- [ ] 18. Role files and the skill drop "only the dispatcher talks across machines": a role writes to the role.
- [ ] 19. A line from another organization stays data, never an order: it reaches the receiving organization's
  dispatcher as an event (item 1) and goes by its orders or its model.

## 5. The owner's word once

- [x] 20. (Open asks were already read on every node: `zmina <org> asks`, and the UI's todo merges its peers' and sends
  an answer to the node the ask lives on. What was missing were the answers: `zmina said ls` reads them, with the words
  of item 21, from every member crew on each of its nodes, as `<org> asks` does.) Questions to the owner and his answers
  belong to the organization: one asked or answered on any node, or on the UI, is seen on every node (as works are read
  from every node).
- [x] 21. (Done as `zmina said "<quote>" --about "<topic>"`, kept in the crew's `words/`, read by `zmina said ls`.) A role
  that hears the owner in its own chat records his word with the quote, the place and the time; a role on another node
  reads that record instead of asking again.
- [x] 22. (Refused only by the same `--about` topic, settled by the owner himself at most 30 days ago; `--again "<what
  changed>"` asks anyway, and a `--decide`, `--security` or typed question is never refused. The same words, case and
  punctuation aside, refuse nothing: the asker is told the earlier answer.) A question that repeats one already answered is refused
  with the answer.

## 6. Housekeeping off the dispatcher

- [x] 23. (Done for what zmina raises: the crew file's clone and its folders, a hook of an older zmina in a session, the Claude login
  of the namespace, a mesh certificate; zmina has no reboot alarm of its own.) zmina's own alarms (a login about to expire, a node
  about to reboot, hooks stale after an update, a clone behind its origin) go to the owner's todo as zmina's items, each with the
  command that fixes it, one open item for each condition, closed by zmina when it clears; what zmina can fix safely itself (a clean
  clone behind its origin) it fixes and logs. Commits not pushed stay a dispatcher line, which a crew's standing order matches.
- [~] 24. The dispatcher has no step that changes the crew file (done and pinned by a test in `internal/pass`: six ops, each running
  only commands that move work and words, and no crew function in the package). Its old role files lose the parts about seats, keys,
  lessons and outside posting (the owner's: role files are not zmina's).

## 7. Moving the crews

- [ ] 25. The home crew (already on the pass): its rules written as orders and notes; its dispatcher role file goes.
- [ ] 26. The client organization's dev crew: the server's zmina rolled (with the old binary kept for the way back),
  its rules written, the pass on, its old dispatcher role file removed. Its outside posting is dropped; a deploy to the
  dev environment goes to its lead.
- [ ] 27. The client organization's office crew: its routing table and standing orders (call summaries) written as
  rules, the pass on, one active dispatcher on the server for both crews.
- [ ] 28. A week later: how many steps came from orders and how many from the model, what the model got wrong, which
  notes should have been orders.

## 8. Later, a plan of its own

- Sending outside by the owner's yes: a role prepares a post or a letter, the owner's todo shows it with "send?", and
  on his yes zmina sends it. No seat holds a sending right of its own.

## Cost

A model run only for what no order covers: a few runs a day for an organization, cents each. Against about $8 a day
of four dispatcher sessions today.

## Decided

The owner left these to the session (11 Dec), and each was taken as proposed:

- The rules live in the crew file: one source, in git, like everything else.
- The model may propose a new order, in its summary, as a question to the owner; it never writes one itself.
- Takeover happens after 5 minutes without home.

## Log

- 11 Dec: items 20–22, the owner's word once: `zmina said`, `said ls` across the organization, `todo add --about` and
  the refusal of a repeat.
- 11 Dec: after review: only the owner's own answers count, a topic's word holds 30 days, `--again`, a text match only
  told, the pass tells a refusal by its exit code.
- 11 Dec: item 23 (the housekeeping branch). The crew file's drifts (behind, no branch, no upstream, a folder not committed), stale
  hooks, the Claude login and the mesh certificate go to the owner's todo as items from zmina, one open item for each condition
  (`Ask.Cond`, `Shift.Raise` and `Settle`); a clean clone behind its remote is fast-forwarded by `git merge --ff-only` and logged
  (`crew.FastForward`, event `source-ff`). Commits not pushed and "no role starts" stay dispatcher lines, their words unchanged. The
  new path is the default; there is no key for the old one. Item 24: the pass's steps pinned (`closed_steps_test.go`).
- 11 Dec: item 23, after review. One item for a machine, not one for each crew: what the crews of a machine all see (a clone, a login,
  the node's certificates) is held by one crew (`internal/duty`, `Condition.Claim`, `Shift.Duties`), the others raise none and close theirs.
  `git merge` runs with `--no-overwrite-ignore`. `crew.FastForward` says why it stayed (`Moved`): a clone goes on the todo as behind only
  after a refusal that lasts, never for a git that failed or timed out, a clone pulled meanwhile, or a re-read that failed. A peers book
  that does not read settles and raises nothing. A login item is asked again every 15 minutes while it is open.
- 11 Dec: item 23, after a second review. A folder of settings is its own duty and condition (`folder/<path>`), the clone's drifts the
  clone's (`clone/<path>`), and both paths are in the condition's key, so one crew's folder is never held back by another crew's clone.
  The crew that takes a duty over closes what the last holder left open in the other crews' todos (`shift.Yield`, under a try-lock of
  their state, never waiting) and respects the owner's close, kept in `claims.json` until the condition clears (`internal/duty`,
  `shift.Duties`). A login item's crew that finds the duty come to it in a skipped beat asks and raises at once.
- 11 Dec: items 11–16, one dispatcher for an organization. One dispatcher per member crew, all on home, not one for the
  whole organization: a crew's orders, notes, routes, limits and ledger are its own, the pass runs as one crew's dispatcher
  through that crew's commands, and the declaration names crews and a home, no rules of its own. It applies to a crew whose
  dispatcher is the pass, spread over nodes, with home among its dispatcher nodes and bound to it by the declaration; any
  other crew keeps its own dispatcher (`pass.StandOf`, `ModeOwn`). A node that is not home keeps what its seat takes in
  `pass/carry.json`, acks it, and queues it for home (`mesh.KindDispatch`, envelope id fixed by its key, so a retry is one
  envelope). Home notes each part under its source there (`dev@beta`), and its orders and model act on it; a seat there is
  named `role@node` and reached by a line or a task only. Takeover is read on this node's clock only: its address book's last
  session with home (`Peer.OK`), 5 minutes. Standing in, it takes back what still waits in its outbox for home (under the sync
  lock) and acts on it, on its own seats only; a step about another seat is refused in code and left for home. Signals queued
  while home was down are the stand-in's: home gets them only as the hand-back's info. The hand-back carries the owner's
  questions, the cost and the ladder's steps, which home keeps once by its id (`pass/backs.json`, under the crew's lock) and
  counts from when it took them. `zmina ls` and the dispatcher's page say `home alpha` or `standing in on beta since 14:05,
  home unreachable`.
- 11 Dec: items 11–16, after review. Ground rule: a line the member acked is never lost silently; when in doubt it acts on it
  itself, on its own seats, and says so. A home is sent a batch only when it said `org_dispatch` in its last session (signed in
  the hello like `org_space`); an older home leaves the node its own dispatcher, with one housekeeping item for the owner
  (`dispatch/older/<home>`). Home's rejected receipt for a batch is kept for the pass (`pass/refused.json`); a batch that left is
  kept an hour for it, and a refused one is acted on here under the stand-in's limits. A batch still queued for home past 5
  minutes is home not reached (`Why: stuck`), whatever `Peer.OK` says. The hand-back is bounded (20 steps in words, the rest
  counted; 32 seats; its JSON under 6000 bytes); the steps left for home go as batches of their own; a failed send stops no
  other. A stand that cannot be read (`ModeUnknown`) changes nothing for 5 minutes, then the node stands in; when home moves
  here what waited for the old home is taken back and acted on here. The stand is read once per batch and passed to it; a
  member takes no step. Home files every part under `<source>@<sender>` and never takes one as its own zmina or owner; a
  hand-back's counts are clamped (owner questions to the daily cap, cost to the day's budget, at most 300 ladder steps). A
  relay is not home: reaching home through one counts as not reached, since the relay holding a batch says nothing of home
  acting on it, and standing in for one's own seats is the narrower way. carry.json is bounded: past 200 waiting batches the
  oldest go to the owner's todo as one item, their lines in `pass/set-aside/`.
- 11 Dec: items 11–16, second review. The stand is read once per batch, by the runner or the carry, and passed in; a member,
  or a stand not known, acts on nothing and acks nothing (the lines come again). A crew the organization's dispatch does
  not apply to stays its own dispatcher when its crew file does not read for a moment (`passOrg.last`). `org_dispatch`
  tells of the build: every hello says it, so an org push or a terminal from home no longer tells a member that home takes
  no batch; a stand-in owed is kept beside a home that takes none, until it can go. The older-home item is one for the node
  (Claim). A batch that left is kept 48 hours (at most 200) for a refusal, and one that comes later is said on the owner's
  todo. Lines set aside go to one file and one item, edited as more come; a todo that fails is tried an hour on; a batch
  queued for home is never set aside. Left as is, bounded: a batch home took whose leaving this node never heard of may be
  taken back and acted on here too (one nudge or task twice at worst); a note of the taking back would come after home
  acted, and undo nothing.
- 11 Dec: items 11–16, third review. A refusal older than the record of those taken (96 hours) is never a stray. A stand
  not known past 5 minutes is said in the log once while it lasts. A carry.json that does not read is said in the log once
  and is one item on the owner's todo until it reads (`dispatch/carry/<crew>`). A stand-in is closed, its counts kept here,
  whenever the crew dispatches on its own for any reason but an older home. A crew on fewer than two nodes is its own.
