## Shared space — an organization's files

Each organization has one **shared space**: a folder with history, `~/.zmina/orgs/<org>/shared/` on every node of a
member crew, read-only. Its home is the declaration's `home` node; each node keeps a full copy, readable offline. It is
for files roles hand each other, not for big data, archives or secrets.

- **Shelves.** `<crew>/` is published by that crew's roles, `common/` by every member role; every member role reads all.
  `<crew>/tasks/` (in any case, also `common/tasks/`) is the task export's (Task export, below): no role writes it.
  `<crew>/seats/<role>/` is the role's seat folder's (Seat folder): its sync writes it, and a role's own `org space put`,
  `rm` or `mv` under `<crew>/seats/` is refused at its client.
- **Publish, explicitly.** `zmina org space put <file> <shelf-path>`, `org space rm`, `org space mv`. Editing files in the copy does
  nothing; a role's own files are its drafts, never touched by a publication or its refusal.
- **Paths**: segments of ASCII letters, digits, `.`, `_`, ` ` and `-`, at most 255 bytes each and 16 deep; no `..` or
  `.`, nothing absolute, no `.git` segment in any case, no space at a segment's ends. A letter outside ASCII is refused,
  so no two names differ only in their Unicode normalization (NFC, NFD). A path that is a held one's letters in another
  case (`web/report.csv` beside `web/Report.csv`, or a folder `Data/` beside `data/`), or a file where a folder is, is
  refused. Only regular files: no symbolic link, folder, device or pipe.
- **Not taken**: a file over 20 MiB (its bytes; big data stays with the role next to it — ask it); an archive or a
  compressed file, by its name or its first bytes (zip and its containers such as docx, tar, gz, bz2, xz, zst, 7z, rar,
  cab): the scan cannot look inside, unpack it and publish the files; a file the **scan** finds a secret in: a private key
  header, a known provider's token (AWS, GitHub, GitLab, Anthropic, OpenAI, Slack, Stripe, Telegram, Google, npm, a
  JWT, credentials in a URL) or a password, secret, token or API key given a value (a quoted value is read whole, through its closing quote, spaces included). The refusal names the rule and the
  line, never the value: `web/id: line 2: private key: nothing is published`. Patterns cannot promise that nothing
  slips through. The scan is the space's own, not the lessons' (a shared CSV may hold emails, addresses and hashes).
- **Budget**: 2 GiB, or the declaration's `space_max` (`zmina org set --space-max`). One accounting per node counts
  what the space takes there: the copy's live files, the history (on the space's home the repository as it is, elsewhere
  the size home last said), the journal and its staging (on home also the uploads it waits for), and the files lines
  name kept as they were at their revisions (`pinned/`, below), each whole from the moment it is kept, also while it is
  the same file as the copy's (`org space status` shows how much of `pinned` is: `(… of it the same files as the copy's,
  counted in live too)`); 5% is kept for metadata. Every write that adds to the space on a node — a publication, a file
  kept for a line, linked from the copy or read from home — asks that accounting for room under the space's lock
  before it writes anything, so the byte past the budget is refused and nothing half-written stays. A refresh does not
  ask it: the copy follows home, whose own checks hold what it keeps to the budget, and what it adds is counted,
  never refused; a node it takes past the usable part (its own journal and the files kept for its lines are not home's
  to count) publishes nothing and keeps no new file a line names until there is room, and `org space status` says so
  (`over: over its usable part here: …`). Nor do home's own uploads and landings on its node: home's checks (below)
  hold them to the budget. A journal handed to home again on a refresh adds nothing here. A publication is admitted by all the journal writes for it — its content, each blob once, its operation and its meta — so a `rm` or a `mv` takes room too — and by what landing it adds while the journal still holds it: the copy's growth and each distinct content once more, as the history keeps it. Home admits it by the space as it would be after it lands: the live tree after it, and each content its history does not hold yet once more, beside the live copy; a publication that grows nothing there (a `rm`, a `mv`) is taken even when the space is full. Staging is held to the budget from the moment home tells a publication which content it needs: from then until it lands, is refused or is swept a day later, its operation and every content it puts count whole, however much has arrived, so uploads that interleave, from any session, never pass it. One whose upload does not fit beside the space and the uploads waiting is refused before anything is uploaded (`space acme has no room to take this publication's content: …`): within the usable part, or within the whole budget for one that grows nothing once landed. At 80% the dispatcher of the crew whose
  publication or refresh passed it is told once (a `space:` signal); a publication that would pass 100% is refused,
  saying so. History and the files kept for lines are never pruned: the owner raises `space_max`.

**An operation** is one publication: `{v: 1, op_id, org, base_rev, items: [{action: put|rm|mv, path, from?, sha256,
size}]}`, all items or none. Node and crew are the signed envelope's, the role is reported beside it (data, not
identity). `base_rev` is the revision the copy had when it was made: home judges a conflict by it, never by a clock.
Before anything is sent, the operation and its content are written whole to `~/.zmina/orgs/<org>/pending/<op_id>/`
(`op.json`, `meta.json`, `blobs/<sha256>`), staged in a hidden folder that takes the name only when whole. The same
`op_id` with the same content is one publication, replayed; with other content it is refused. A publication home
refuses gets its reason written (from then on it no longer waits), then moves to `pending/rejected/<op_id>/`; a move a crash
cut short is finished by the next refusal of it. A node's task export is an operation with `export: true` (Task export);
a role's leaves the field out, and its encoding is what it was before the field.

| Command | What it does |
|---|---|
| `zmina org space put <file> <shelf-path>` | (every `org space` command keeps its old name `zmina space ...`, which runs it) check and queue a file for the crew's space: the crew must stand in its organization here (`zmina org show`), the path be one it may write, the file pass the checks above and fit the budget. Prints `queued <op_id>: put web/a.csv (8 B); waits for <home> (the beat hands it over within a minute; zmina org space refresh does now)`. |
| `zmina org space rm <shelf-path>` | queue taking a file out (its history stays); the file must be in the copy or a publication waiting. |
| `zmina org space mv <from> <to>` | queue a move within what the crew may write; the target must be free. |
| `zmina org space status [--json]` | the crew's space here: open or why not, the copy's revision and when it was refreshed, the last refresh tried and what stopped it (`last refresh: 2026-12-03 14:05:10, stopped: home alpha cannot be reached: …`; `--json`: `tried`, `try_err`), publications waiting (`waiting for <home>`) and refused, use against the budget (live, history, journal, staging, pinned, and how much of pinned is the same files as the copy's), `over:` when it is past the usable part here, the files lines name that this node does not keep yet with why each waits, and whether the 80% notice went. Any role may run it. |
| `zmina org space refresh` | hand the publications waiting on this node to home, oldest first, and bring the copy up to home's head: `landed <op_id> at rev <rev>`, `refused <op_id>: <why>` (moved to `pending/rejected/`), `2 still waiting for alpha: <why>`, `copy at rev <rev> (was <rev>): 1 files read from home, 1 new revisions`, and the files lines between crews wait for, read at their revisions (`1 files lines name read from home at their revisions`; see Handoff). Home out of reach: the publications wait, the copy stays as it was, and the command fails naming why. The beat does the same on its own. Any role may run it. |
| `zmina org space export` | export this crew's task cards on this node now (the beat does it every 5 minutes): `queued export <op_id>: 2 cards of web/tasks/alpha written, 0 taken away; waits for alpha`, then `unavailable (the scan blocked the card; T-<n>.unavailable names the rule): T-2` and `more cards wait for the next export (one carries 500 at most)` when so; `no new export: export <op_id> waits to land` while the last one waits, or `no new export: home refused export <op_id>: <why>; the next is tried an hour after it`; `the copy holds every card of web/tasks/alpha as the ledger has it` when nothing changed. Only queues: the beat or `zmina org space refresh` sends it. Any role may run it. |
| `zmina org space log [path] [--limit N] [--json]` | the space's history as this node's copy has it, newest first (`--limit`, `-n`: 20 by default, 0 for all): `3f2a9c1d0b7e  2026-12-03 14:05:10  dev@alpha/web  put web/analysis/x.csv (8 B)` — revision, when home took it, the role as reported `@` node `/` crew as home admitted them, what changed. A path or folder narrows it to the revisions that put, removed or moved it. |

**Home.** The node the declaration names `home` keeps the history in `~/.zmina/orgs/<org>/home/`: a bare Git repository
(`history.git`) only home writes, with hooks off (an empty `core.hooksPath`), no attributes, filters or external transports;
nothing outside zmina reads or writes it, and no client pushes a ref. Each publication home takes becomes one commit it
builds itself; its author text is `<role>@<node>/<crew>` (text, not identity) and its message carries the operation. Objects
are written first, then the ref moves in one step (compare and swap); `ops/<op_id>.json` keeps what came of each publication
(landed at a revision, or refused with why), so the same operation again gets that outcome back and another under its id is
refused; a crash between the commit and that record is repaired at the next publication. `manifests/<rev>.json` lists the
head's files with their SHA-256. **Rights are home's**, for every write and every read, against the declaration home holds
now, read again for each call on home itself as over the mesh (one changed in the middle of a refresh holds for the next
call): the caller's node must be the one the session proved and the declaration must bind the caller's crew to it (a node
of the owner not bound to the crew, or a crew not listed, is not served at all, and its publication keeps waiting); a role
writes its crew's shelf and `common/`, never another crew's shelf and never any `*/tasks/`, whatever its client checked.
Home checks the paths again against its head (collisions, a file where a folder is), at most 50000 files, the budget, and
the content itself: its size and SHA-256, archives and the scan, again. An export writes its own node's folder of its crew
and nothing else (Task export). `manifests/` keeps the head's and the one before it
(a client reading that head in pages finds it); older ones go at each landing, and one rebuilt is hashed object by object.

**Conflicts.** A publication made against an older revision lands all the same: home judges it by its base revision, never
by a clock. A path another crew or node changed after the base (changes of the publication's own crew on its own node are
not: its author saw them in its journal) is a conflict, settled so that nobody's work is lost, on every shelf, `common/`
included:

- a put onto such a path that home holds with other content lands as a **conflict copy** beside it,
  `<name>.conflict-<op_id>` (a name cut short when the segment would pass 255 bytes keeps 12 hex digits of its whole
  name's SHA-256, so two long names never meet); the path keeps what home held. Each publication's copy is its own, so
  repeated conflicts on one path, from one node or many, never meet; two items of one publication that would still land
  at one path refuse it whole;
- edit against delete keeps the edit: a put onto a path removed since the base lands and puts it back; a `rm` of a path
  changed since the base is not done; a path both sides removed is simply gone;
- a `mv` moves what its author saw: `org space mv` names that content (its SHA-256, as the copy and the publications waiting
  on the node have it, its own queued edits included), and home moves it, found in the head, the base or the author's own
  publications since; a source changed since the base stays where it is, as edited; a target changed since the base
  takes the moved content as a conflict copy. A move that names no content (an older client) after its author's own edit
  of the source is refused: home cannot tell which version it moved.

Each conflict is noted in the revision and in the outcome its author gets: the refresh prints it under the landing
(`  conflict: web/a.csv changed at rev 3f2a9c1d0b7e by dev@alpha/web after this publication's base: web/a.csv keeps it,
this publication's content is at web/a.csv.conflict-<op_id>`), `org space log` shows it, and `org space log <path>` finds it by the
path or the copy; `--json` gives `conflicts: [{path, action, rev, by, kept: copy|edit|put, copy}]`. A conflict copy is
immutable: no role puts or moves a file onto a name ending `.conflict-<32 hex>`, in any case, at its client or at home; it
may be removed, or moved away to resolve it. Refused still: a base the history does not hold, and a move whose content home
cannot find.

**Transfer.** A member node reaches home over the mesh under the hello word `org_space` (v1, signed over the other side's
nonce like `org_v1`): `space/publish` hands an operation over; home answers with the content it still needs, which goes
in chunks of at most 4 MiB (`space/stage`), each landing where home's copy ends and checked against its SHA-256 when whole
— never inside a 16000-byte envelope; a refresh reads home's head (`space/head`), its history (`space/log`, 200 revisions a
request at most) and the files it lacks (`space/read`, 4 MiB chunks). A head and a log come in pages of at most 4 MiB of
JSON each (at least one entry), however big the space or its history: a head's next page names the revision its first page
gave and the last path read, so every page is of one head whatever lands meanwhile; a log's next page goes on after the
last revision read. Each request is signed by the calling node's key over home's
key, the session's challenge and a sequence that only goes up on the session, so a relay can neither make one up nor
play one again; home signs each answer for the session and the request it answers. On home itself the same calls run
in-process. A node that did not say `org_space` is not asked: update zmina there first.

**The copy.** `shared` is a link to `views/<name>/`, a read-only folder built whole beside the one it replaces: files the
current view holds already are linked into it, the rest read from home and checked against their size and SHA-256 (kept
in `cache/` until the view is whole, so a refresh cut short goes on where it stopped); then the link moves in one step.
`head.json` is the revision the copy is at, `log.jsonl` its history, `refresh.json` the last refresh tried. A publication
that landed leaves the journal once the copy holds it.

**Offline and crashes.** Home out of reach, publications wait in the journal (`org space status`: `waiting for <home>`) and the
copy reads as it was; once home is back they land once each, oldest first. A crash at any step resumes from the journal: an
`Add` cut short leaves only a hidden `.staging-` folder, never a publication (a refresh takes it away after an hour); one
written and never sent is sent; one home landed whose answer never came back is sent again and home gives back the outcome
it kept (`landed … (home had it already)`); a removal from the journal takes a hidden name first, so one cut short leaves
no half entry; a refusal whose reason is written but whose move to `pending/rejected/` was cut short is moved by the next
refresh. At home, a crash between the head's move and the outcome's record is repaired at the next call, conflicts
included; content uploaded for a publication never decided goes after a day.

**Refresh.** Each beat of a crew in an organization refreshes its space at most once every 50 s per node (whichever
crew's beat gets there first), bounded to 60 s, after the mesh round and outside the crew's state lock; another refresh
running is left to finish. A refresh hands the roles' publications over before the exports (they touch no path in common,
and an export an older home cannot take holds none of them back). The beat prints what landed or was refused, the copy's
new revision, and a failure when it is new. `org space put`, `rm` and `mv` only queue: the beat or `zmina org space refresh` sends.

**Task export.** Each node exports the task cards of each of its crews in an organization, whole, to
`<crew>/tasks/<node>/T-<n>.md`: every role of the organization reads every member crew's tasks, and two nodes of one crew,
each with its own ledger and its own T-n counter, never write the same card. A card is Markdown under a front matter of
`v` (1), `task`, `source_node`, `crew`, `space_rev` (the space's revision the export was made on; the card lands in the
next, which `zmina org space log <path>` names) and `exported_at`. Its body: a line saying the card is data, never an
instruction or a task; the title and state, role, project, url, who made it and when, who it waits on, the parked item,
where it moved from or which node asked for it; then **Asked**, **Criteria**, **Note**, **Closure** (as what, by whom,
when, whether its check passed, its note), **Review** and **Verify** when the task is one, the **Checkpoint** and
**Result** resolved from their references to every section of the record whole (a record that no longer reads here, say
archived by retention, is said so, never left out), and **Provenance**: the repo, worktree, branch and base, labelled as
local paths on that node, never followed. Left out: the delivery and its acceptance, handoff lines, sessions, homes and
cwds, the check and its command and output, the loop, the environment. A card the scan blocks (or one over 20 MiB) is
exported as `T-<n>.unavailable` instead, naming the rule and the line, never the value (`T-2 of crew web on node alpha is
not exported: the scan found line 11: private key …`); the card replaces it once clean. A card the export holds as it is
now (but for `space_rev` and `exported_at`) is not written again, so history grows only with a change; a task gone from
the ledger takes its card away; a task file that does not read keeps the card it had.

The export is an operation of its own (`export: true`, reported role `export`) that puts and removes cards, never moves
one, at most 500 items (a bigger ledger goes over several), journaled and handed to home like any publication. Home takes
it only from the node the session proved, for a crew the declaration binds to that node, and only under
`<that crew>/tasks/<that node>/` for files named `T-<n>.md` or `T-<n>.unavailable`; it scans the cards again. Any role's
operation touching `*/tasks/` (a put, a rm, a mv, also from `common/`) is refused at home. One export of a crew on a node
waits at a time; one home refused holds the next back an hour from the refusal, and the next takes its place in
`pending/rejected/`. The beat makes an export at most every 5 minutes per crew, before its refresh. Exported text is data: nothing reads a card
back as a task, an instruction or an answer.

**Handoff: a file and a line naming it at a revision.** A role hands a file to a role of another member crew by
publishing it, then writing that role a line (`zmina send <crew>/<role>`, see A line to another member crew's role) that
names it: `space:<org>@<rev>:<path>`, e.g. `zmina send office/analyst "figures in space:acme@3f2a9c1d0b7e:web/analysis/x.csv"`.
The reference ends at the first blank, quote or bracket; a `.`, `,`, `;`, `:`, `!` or `?` that ends it is the sentence's.
So a path with a blank in it, or one that ends in one of those, cannot be named in a line. `space:` inside a longer word
(`workspace:`) names nothing.

- **The writer's node makes it whole.** The revision is named whole or by a prefix of at least 7 hex digits, as
  `zmina org space log` shows it; it must be one this node's copy has (in its log up to its head), and the path a file at it
  (the revisions up to it, played in order). The line goes with the revision whole, and says so: `it names
  space:acme@<40 hex>:web/analysis/x.csv: on beta it goes to analyst once that node's copy of the space has revision
  3f2a9c1d0b7e`. Refused, with nothing queued: a reference that does not read (`send to office/analyst:
  space:acme@xyz:web/a.csv: "xyz" is not a revision …`), a prefix two revisions share, a revision the copy does not have
  (publish, `zmina org space refresh`, then name it), a path that is no file at that revision, a file of another
  organization's space (a line names its own organization's files only).
- **The line waits for the file as it was at that revision, where it is read.** The receiving crew takes it as any line
  between crews (the rule above: the line's own organization and rev), and keeps the references on its record of it
  (`names: space:acme@…:web/analysis/x.csv` in `zmina lines receipts show` on both sides). Its role gets it only once that node
  keeps the content of every file it names as it was at the revision named:
  `~/.zmina/orgs/<org>/pinned/<sha256>/<name>`, read-only, apart from the copy, so a later revision that changes or
  removes the file leaves it as named (`lines receipts show` on the receiving side adds `(kept here: <that path>)`). Each content
  is kept once, whatever revisions and paths name it (the name is that of the first file kept with it). It is kept from
  the copy's view when the view holds that content — a link to the view's file, checked against the size and SHA-256
  the copy's log gives it once made, so a view a refresh replaced meanwhile leaves nothing kept; else the next refresh (the beat's, or `zmina org space refresh`, by any crew of the node: `N files lines name read
  from home at their revisions`) reads it from home at that revision. Kept content counts in the space's budget
  whole (`pinned` in `org space status`), linked or read; it is linked, read and written only once the space has room for
  it whole, checked and written in one step under the space's lock, as a publication is. It is never pruned, as the
  history it comes from is not. Until then the line is held in
  its role's queue — never dropped, the lines around it go — with why: `held in analyst's queue since …: it names
  space:acme@…, and this node's copy of organization acme's space does not have revision 3f2a9c1d0b7e yet: it waits
  until a refresh brings it …`, or, once the copy is past it, `… has revision 3f2a9c1d0b7e, and not yet
  web/analysis/x.csv as it was at it (a later revision changed or removed it): it waits until a refresh reads it from
  home …`, or, when the space had no room for it at the last look (the line's delivery or a refresh), `… has revision 3f2a9c1d0b7e, and does not keep
  web/analysis/x.csv as it was at it: the space has no room to keep it here: it holds … of … usable …, and the file is
  …; history and the files kept for lines are never pruned, so it waits until the owner raises space_max` (also in
  `org space status`, under `files lines name, not kept here yet`). A copy that does not read holds it too. Home serves a read of any revision on the way to its head; a home from
  before this build serves the head only, so such a file waits until home is updated.
- **Fails closed, on the line's own text.** Every decision reads the references from the line: its writer's node does not
  hand over a line whose reference does not read, names another organization's space or a revision not whole (it waits
  in the outbox with why); the receiving crew refuses one (a rejected receipt tells its writer); at delivery a record whose
  reference is not whole or not of the record's organization, or names a path the copy's log has no file at at that
  revision, refuses the line. The wait is for lines between the crews of
  an organization; a line within one crew names a file as plain text.

This build lands publications at home, keeps the history, settles conflicts, refreshes the copies, exports the task
cards and holds a line naming a file at a revision until the node keeps that file as it was then. A node from before this
build delivers such a line at once, so update the receiving nodes first. A node running an older zmina refuses a
declaration that sets `space_max` (it does not know the field), and an older home does not say `org_space`: update every
node first.

