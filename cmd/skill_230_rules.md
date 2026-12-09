## Rules — how a kind did in shadow

`zmina rules report [--kind <kind>] [--since 7d] [--json]` reads the typed asks (Todo, Typed asks in shadow) and
prints, per kind the crew file sets or that has shadow asks, one line of counts and one of the verdict:

```
accept (shadow): 12 asks, 11 answered: 10 agree, 0 false-yes, 1 missed; 1 open · baselines: 4 the owner's, 7 a role's · since 2026-06-01 (9 days)
  ready: the owner may set it on in the crew file
```

`asks` are the kind's typed asks that ran in shadow (`--since`: made that recently; default all); a look zmina put to
the owner on a disagreement is not one, its answer is its item's. `answered` were compared with the answer of whoever
decides today (`agree`, `false-yes`, `missed`); `open` wait for that answer or for the rule's pass; `closed
unanswered` (shown when there are some) were closed by zmina, a lapse or an until, and compare with nothing.
`baselines` say whose answer each was: the owner's (he answered it, redid the decided item, or answered its look) or
a role's (a role took it, a lead answered). A look left open after the owner redid its item counts for nothing.

**Ready** when every gate holds: 7 days or more since whichever came later, the kind's first counted ask or its last
demotion (his answer in words to an item its rule took, as the rules journal or the item keeps it; `since`
and `first` say from when), at least 10 answered, no false-yes, at most 20% missed, and no look on a role's
disagreement still waiting for the owner. Otherwise `not
ready:` names each gate it misses; fewer than 10 answered 21 days after that start reads `not enough: <n> answered
in <d> days, stays in shadow`. A kind with no typed asks reads `no shadow data`; with no kind set and none run, one
line says so. The report only reads: it never turns a kind on (the owner does, below), writes no ask
and keeps nothing. `--json`: `{"kinds": [{kind, mode, asks, answered, agree, false_yes, missed, open, unanswered,
by_owner, by_role, looks_open, first, days, ready, why}]}`.

accept counts its two forms apart in a line under its counts, when a batch item exists: `task 9
answered of 10 (…) · batch 2 answered of 2 (…) · held by design 1 (outside missed) · readiness reads both forms`.
Held by design: answered items the rule sent to the owner by design (`stored format` or `rules` failed) that their
decider took. The counts above it and the gate read both forms, and a held item is no miss: the counts say `, 1 held by
design` after `missed`, and it stays out of the missed share. `--json` adds `held_by_design` and, for accept, `task` and `batch`
objects of `asks, answered, agree, false_yes, missed, held_by_design, open`.

### A kind on: a rule that takes a yes

`zmina rules set <kind> <off|shadow|on>` writes the kind's mode in the crew file's `rules:`, from the owner's shell only
(a role, or a Codex seat, is refused; `zmina seat set` refuses `rules:` to everyone). `on` counts only when the owner's
hand last wrote it: the newest crew history version that changed the kind's mode has `by: hand`. A mode last changed
by a role's command, by an edit zmina only noticed (`edited by hand`: owner and role cannot be told apart), by a whole
file the owner put in place that changed `rules:` (`crew pull --write`, `crew history --restore`: kept as `by: hand,
carried`, its values written elsewhere; both commands say so), by an edit
not recorded yet, or older than the history keeps, reads as shadow; so does `on` for a kind this build does not act on
(accept, crew-sync, seat and every `criteria:<kind>` act; priority reads as shadow). `zmina rules set criteria:card on`
writes `rules: {criteria: {card: on}}`; `zmina rules set pings <n>` writes `rules.pings` (0 to 50, 0 takes it out), the
owner's shell only too. `rules set <kind> on` over an `on` he did not write
records it as his (through shadow, two versions). The mode is read from the file as it is when the rule acts, the same
bytes the history is asked about: a crew loaded before the owner set a kind off never acts on its old `on`. A bound is
his as the mode is: the kind's whole value counts, so `seat` reads as shadow when the newest version that changed its
`max` is not his hand's (`zmina rules set seat on` takes it, and says `seat max <n>`), and `rules.pings` acts only as
his hand last wrote it, else it reads as 0 (every sample a look; doctor: `rules: pings 9 in the file, read as 0: …`;
`zmina rules set pings <n>` takes it). Doctor's `rules` line says the mode each kind acts in; a warning
line each `on` read as shadow: `rules: accept on in the file, read as shadow: last changed by dev (zmina crew pull
node1) 2026-06-01 10:00, not by the owner's hand`.

A typed ask made while accept is on has `rule.mode: on`; its verdict is shown, not hidden. The pass gathers the facts as
in shadow; on a yes, while the ask is still open, it reads the ledger's facts again with the head the worktree is at
now, and only a yes still moves local main to the gate's merge as the merge loop does (checkout on main and clean, main
where the gate found it, a fast-forward). Then the ask closes `yes`, `closed_by: rule accept v1`, the task records the
merge (`loop`), and a decided item for the owner's digest lands (role `zmina`, `rule.of` the ask): `Took T-1's reviewed
work into local main (main a1b2c3d -> d4e5f6a), rule accept v1 answering A-1`. The asker is told (when up), the dispatcher gets a note; events
`loop-merged`, `rule-taken`. Nothing is pushed, tagged or installed. A yes that can no longer be taken (the task or
main moved, the checkout is not clean) leaves the ask open for its answer (event `rule-not-taken`); an owner verdict
leaves it to whoever decides it today, as any ask. An ask made on whose kind is no longer on when the pass runs is
shadow. `todo decided --rule accept` stays compared in shadow: the role took it already.
A batch item (`todo decided --branch`) is a decided item, so compared in shadow; one held as on is judged on what it stored and
never taken (event `rule-not-taken`): a batch goes into local main by its lander's merge, the item stays open.

**crew-sync on.** A crew push ask made with `--rule crew-sync` while the kind is on has `rule.mode: on`. On a yes, while
the ask is open, the pass runs the checks the owner's yes through a plugin passes, on the files as they are now (this
node's file still the ask's source, the ask's sums and diff its own, the diff whole, the owner's node, the crew's key);
only when all pass does the ask close `yes`, `closed_by: rule crew-sync v1`, spent as his yes would be, and the push it
holds runs once, signed with `owner.key`, based on the file there the ask kept (event `crew-push`). Pushed: a decided
item `Pushed the crew file to node1 by rule` lands; to undo it, push the node's file before from `zmina crew history`.
Refused (drift there) or failed: nothing taken, event `rule-not-taken`, and the dispatcher's note says to ask again. A
check that fails before the close leaves the ask open for the owner.

**seat on.** A typed seat ask made while seat is on: on a yes, while the ask is open, the ledger's facts are read again
(the host's and the plan's as the pass found them), and only a yes on the same role at the same `instances:` sets
`instances:` one up in the crew file, as `zmina seat set <role> instances=N+1` does (history `by: zmina`, how `zmina
seat set dev instances=3 (rule seat v1, A-1)`). The ask closes by the rule, a decided item lands (`Set dev's instances
to 3 (from 2) for T-2, queued at a busy one, rule seat v1 answering A-1`), and `rules.json` keeps `{kind: seat, what: seat-added, item, role, from, to}`. The ticker then
looks at it on every beat: once nothing has queued at the role and its newest instance (`dev#3`) has held no task for
2h (`empty`, since the first beat that saw it idle), the rule sets `instances:` back to `from`, with a decided item of
its own (`Took back the instance of dev by rule`, `rule.of` the ask, `task` and the event's task the one the ask named;
his redo of it demotes seat too) and `seat-back` in the journal. It takes
it back only while seat still reads on: otherwise, or when `instances:` is no longer the `to` it set, the instance stays,
the journal says `seat-left` with why, event `rule-not-taken`, and the dispatcher's note names the `seat set` to take it
back by hand. Additions in a row on one role (2 -> 3 on 1 -> 2) unwind newest first: the older waits under the newer
(its `empty` clock runs meanwhile, its `to` is not compared), and once the newer is back at its `from` the older is
taken back to its own on a later beat. On a crew that declares `nodes:` each edit is made on this node's file only, as
`zmina seat set`'s: the dispatcher's note says so and that `zmina crew push <node>` sends it. `todo decided --rule seat`
stays compared in shadow.

**Demotion.** The owner's redo of an item a rule took (`todo answer` on it, any channel) demotes the kind to shadow at
once: `rules.json` in the crew directory (a journal, beside `loop.json`) gets `{kind, what: demoted, at, item, by,
why}`, the item `rule.agreed: false-yes`, event `rule-demoted`, and the dispatcher's note says so; so does his answer in
words to a sample of a draft a rule accepted (below). The demotion is written before the item closes: a close that fails or
stops halfway leaves the kind demoted and the item open to answer again, never his answer kept with the kind still on. The next ask of the kind is shadow. `zmina rules resume <kind>` (owner's shell only) appends `resumed` and the kind acts as the file says
again (event `rule-resumed`). A `rules.json` that does not read demotes every kind that acts (each `criteria:<kind>` the
crew file names too), no instance is taken back and `rules resume` is refused, writing nothing over it, while it does not read. The item he answered keeps his redo as well:
an item a rule took, answered in words after the kind's last `resumed`, demotes the kind whatever `rules.json` says, so a
journal that did not read when he answered, reads again later or is gone never lets the kind act before his resume; asks
that do not read demote every kind that acts the same way, until they read again: the why names each file to mend, and
`rules resume` is refused naming it, writing nothing.

**A take that stopped.** Each take is kept in `rules.json` as an intent before its effect (`{kind, what: taking, item,
by}` and what tells afterwards whether it happened: accept's `repo`, `base`, `merge`, `head`; seat's `role`, `from`, `to`;
a meaning kind's draft number `n`) and an end once its record is whole (`taken`, or `not-taken` with why). A take that
stopped between the two (the process died, a write failed) leaves its intent open, and the next pass of the rules, before
it gathers anything, reads the effect where it lives: accept, whether main holds the merge; seat, whether `instances:` is
`to`; a meaning kind, whether the ask is closed by the rule. When it is there the record is completed, each part only when
it is missing (the task's merge, the ask closed by the rule, the owner's one item, `seat-added`), event `rule-recovered`;
when it is not, the take ends `not-taken` (event `rule-not-taken`) and the ask waits for its answer. A crew push is never
sent again: an ask still open sent nothing; one closed whose result never came back gets `result unknown …` and a decided
item `A crew push to node1 by rule: whether it went is unknown` (`zmina crew pull node1` shows whether it did). A take
whose effect cannot be read now (main does not read) stays open for a later pass; the ticker starts a pass while one is
open, whatever the crew file sets. An ask whose verdict was kept but whose take never began (the process died between)
waits for its answer as any ask.

### A kind read by meaning: drafts accepted by criteria

A role that wrote a draft of a kind the owner wrote criteria for (Criteria) asks `zmina todo add --rule criteria:<kind>
--draft <path> [--task T-n] [<text>]`: a decision, its words `Accept the card draft <path>: does it meet the owner's
criteria?` and recommendation `accept it` when it gives none. zmina keeps on the ask the draft's absolute path and the
sha256 of its text then (`rule.draft`, `rule.draft_sum`); the draft must read as one (UTF-8, not empty, at most 256 KiB).
`--draft` with no `--rule criteria:<kind>` is refused. With the kind off (`rules:` names it not, or `criteria: {card: off}`)
the ask is an ordinary one, no check runs. `todo decided --rule criteria:<kind> --draft <path>` records a draft the role
accepted itself (`decide: on`), compared in shadow.

**The mark.** The ask open is the draft's mark: `zmina criteria drafts` lists it as `draft`, so its readers know it is not
accepted yet; closing the ask takes the mark away (accepted or not, as Criteria says).

**The check and the rule.** The rules' pass runs zmina's checker on the draft as `criteria check` does (Criteria): the
author is the role that asked (its copy's role sets the family), the checker of the other family, the default model and
budget, `by: zmina rules`, the check keeping the ask (`ask`). A draft the owner's hand asked about has no author: no check
runs, the verdict is owner. The ask keeps the check's number (`rule.check`). Rule `criteria:<kind> v1`: yes only when every
fact holds: `ask marks` (neither `--decide` nor `--security`), `criteria` (the owner wrote some), `check` (one ran and
answered: pass or fail), `checker` (of another family than the author's), `version` (the latest), `criteria sum` (the
version file still the text the checker read), `draft` (the text the ask named, the checker read and the file holds now),
`met` (every criterion), `first try` (no earlier check of the same text under the same version failed: a pass after a fail
may be the checker's noise), `checker bounds` (the checker was held to a spend cap and to the two texts: a Claude one; a
Codex one is never run, as Criteria says), `criteria by` (the latest version is one the owner's `criteria set` wrote: its
record there, with the file's sum). When the latest version is not the owner's no checker runs at all. In shadow it is measured as any typed ask (`rules
report --kind criteria:card`); the disagreement look asks `Should the card draft <path> be accepted?`.

**On.** Set by the owner's hand (`zmina rules set criteria:card on`), a yes while the ask is open reads the check again
against its files (the version file and the draft still the texts it read, the version still the latest and the owner's,
the checker bounded, `rules.json` readable) and only then closes the ask `yes`, `closed_by: rule criteria:card v1`: the draft is accepted, its mark gone.
The asker is told, the dispatcher gets a note, event `rule-taken`. What lands for the owner:
- **A decided item** (one line in his digest), `Accepted the card draft <file> by rule`; his redo of it demotes the kind.
- **A sample instead**, for the first 10 drafts the kind accepted since it was first on or last resumed and one of each 5
  after (11th-15th, 16th-20th, ...), which one drawn at random as they come (one chance in the drafts left in the five,
  the last sure when none was drawn), so the count tells no role which draft he reads: a decision of role `zmina`,
  `rule.sample: true`, recommendation `fine`, its text the check (each criterion with the checker's quote), how to answer,
  then the draft whole as the checker read it (up to the 256 KiB a checker reads; the item keeps it whatever becomes of the
  file; a file whose sum is no longer the checked one is said and not shown). `todo ls` shows its title, `todo ls --full`
  the text. His yes (or its lapse, which takes the recommendation) leaves it; his answer in words demotes the kind, as a redo does. It reaches him at once (class
  decide) while fewer than `rules.pings` samples did so in the last 24 hours, every kind read by meaning together;
  otherwise it is a look, for his digest. With no `pings`, or a `pings` not last written by his hand, every sample is a look.
A yes that can no longer be taken (the check is stale, a newer criteria version, `rules.json` does not read) leaves the ask
open for its answer (event `rule-not-taken`). The counts are in the asks themselves: no state is kept for them.

### The priority rule

`rules: {priority: shadow}` and the owner's `rank:` in each crew file order the crews of this machine for one thing: the
seat start after a memory shortage. While the host is short of memory every crew's ticker starts nothing (The ticker, item
2); the first beat memory is enough again, a crew that came into it holding its starts judges whether another crew goes
first. No role asks it (`todo add --rule priority` is refused); nothing is kept on an ask, and `rules report` has no data
for it.

The facts, each read by zmina: every other crew under `~/.zmina` of this user whose ticker beat in the last 3 minutes, is
not stopped or retired, and holds a start (it holds its starts for memory, or waits by this rule); its `rank:` and its
oldest waiting task (open, its role not up, waiting since its creation or last state change). A crew another user runs on
the machine is not read, and is not ranked against. The order: a ranked crew before an unranked one, the lower rank first;
a tie, and the unranked crews among themselves, by the older waiting task (a crew with none waiting last); then the name.
Yes (this crew waits) only when every crew holding a start was read (a state that does not read: owner), a `rank:` is
written in this crew or one holding a start (with no rank anywhere starts go as before), another crew holding a start goes
first, and this crew has waited under 10 minutes in a row. Owner is the start as without the rule.

In shadow (and `on`, which this build reads as shadow) a yes is logged once, `rule-shadow` (`rule priority v1 said yes, in
shadow: dev would wait, acme (rank 1, T-3 waiting 12m) before acme-office (rank 2, T-9 waiting 40m); started as without
the rule`), and the start goes on. Acting on it, the crew starts nothing that beat and says it holds a start, so the crew
ahead starts first and memory is read again before the next: `start-held` once a row, and the dispatcher hears `dev: not
started yet, rule priority v1 lets another crew start first: acme (rank 1, …) before …; started once it has, or in 10m
at most`. No field of `state.json` is added: the wait is a key of `record_notified`, as the shortage is. Off, or no
`rank:` anywhere: starts behave as before.

