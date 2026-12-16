## Seat folder — one folder over a role's nodes

A role placed on two or more nodes (a twin, a roamer, or a copy on each) has its files where its `dir` is on each node, and
each node's are its own. **`folder: <path>`** on the role makes one folder of them: the same path under the role's `dir` on
every node of its place (`analyst/` under `/srv/acme` on one node, under `/Users/alex/acme` on another), kept the same
through the organization's shared space (Shared space). What a copy writes there reaches the other nodes by itself, at
their beats; nothing is ever lost: a file both sides changed is kept twice.

**Update every node of the place first.** A zmina from before this build refuses a crew file with `folder:` (an unknown
role key) and so stops running the crew on that node: add the key only once every node of the crew runs this build or a
later one.

```yaml
org: acme
nodes: {alpha: {dir: /srv/acme}, beta: {dir: ~/acme}}
roles:
  analyst:
    place: [alpha, beta]
    twin: true
    folder: analyst                   # one path, relative to the role's dir
    folder_skip: ["free-products/*/data/**", "*.parquet"]
    folder_max: 200M                  # what its shelf may take (default 200M)
```

- **Seeded first, on each node.** A node syncs a folder only once it has seeded it: until `zmina seat folder seed <role>`
  has run there, the beat leaves the folder alone (nothing published, nothing written, no state kept), and `status` and
  doctor say it `waits for its first seed here` with the commands. So the operator sees, with `seed <role> --dry-run`,
  what the first sync would publish, write, keep as a conflict copy, refuse and leave out, before it does any of it; a dry
  seed releases nothing. The hold is per node: each node of the place is seeded on that node, in either order (the
  second's seed merges with what the first published, below). It is the state file that says a node seeded
  (`seat-folder/<role>.json`): a node that synced the folder before this rule goes on as it did; a seed that fails
  before its first write keeps the hold; a seed cut short after it leaves the rest to the beat; a state file lost puts
  the node back in the hold.
- **Refused, never half taken.** `folder:` is ignored, with a load warning that says why (`role X: folder: is ignored: …`,
  in `zmina doctor`), for a crew whose file says no `org:`, the dispatcher, a temporary role, a pool (`instances` over 1),
  a role whose place lists fewer than two nodes of the file, a path that is absolute (or starts with `~`), has a `..`, or
  is the role's dir itself, a `folder_skip` glob that does not read, and a `folder_max` that is no size above 0 (what the
  folder leaves out or may take is not guessed). `folder_skip` or `folder_max` with no `folder:` are warned of and mean
  nothing. A twin's memory folder is apart from it and synced as it always was (Twins).
- **The shelf** is `<crew>/seats/<role>/` in the space: the crew's own, so every member role of the organization reads it
  (as any file of the space) and only the folder's sync writes it. A role's own `zmina org space put`, `rm` or `mv` of a
  path under `<crew>/seats/` is refused at its client, naming why (`… holds the crew's seat folders, each published by its
  role's folder sync …`); home cannot tell the two apart (both are the crew's), so that is a guard against a slip, not a
  right. The task export writes `<crew>/tasks/`, never `seats/`.

**What it carries.** Regular files under the folder, at any depth the space's paths allow (Shared space: Paths, with
`<crew>/seats/<role>/` in front). Never: a name or a folder starting with `.` (`.git/`, `.env`), a conflict copy (a name
with `.conflict-`), a symbolic link (to a file or a folder, inside or out: never followed; a folder that is a link is not
synced at all, and status says so), anything that is no regular file. Kept on the node as they are, **not carried**,
listed in `zmina seat folder status`, never an error and never tried again until they change: a path a `folder_skip`
glob matches (relative to the folder; `*` within a name, `**` any number of folders; a folder that matches is left out
whole, on both sides: what is under it is neither published, nor brought here, nor removed, here or on another node, also
when the glob is added after the files were synced), a file over the space's 20 MiB, an archive or compressed file (by its name or its first bytes). **Refused**, kept on
the node, listed with the rule, said once on the beat and warned of by `zmina doctor` until it changes: a file the scan
finds a secret in (the rule and the line, never the value), a name the space's path rules refuse, a file home refused.
**Shelf full**: a file that would take the shelf past `folder_max` (or the space's budget, whichever is less: the files
the copy holds there, home's conflict copies included, and what waits to land) is not published, kept, said once, and
warned of by doctor; it goes when there is room (a file removed, a bigger `folder_max`).

**The sync.** Each beat of the crew, on each node, after the space's refresh (or with the copy as it is, when the beat
does none), syncs the folder of each role placed on the node and seeded there, one role at a time under its lock
(`seat-folder/<role>.lock` next to the crew file). The node keeps, in `seat-folder/<role>.json`, the manifest it and the
space last agreed on (each path's SHA-256, and the space's revision it was taken at), the publications waiting, the files
held and why, and the conflict copies it wrote. Then each file goes the way it changed since that agreement:

- **changed here** (new, or another content): published, a put of it on the shelf (the space's checks: the scan,
  archives, the size, the paths, the budget); **removed here**: its rm. The agreed content moves only once the
  publication **landed** (the copy's log names it); refused at home, the file is held as refused (published with others,
  each is tried alone next, so one bad file holds no other back); the space full for now, it waits for the next beat;
- **changed in the space** while the file here is the agreed one (or absent and never agreed): written into the folder,
  whole (a hidden temporary file beside it takes its name; never over a file made or changed meanwhile, checked again
  just before), a new file 0644 (0600 in a folder others may not read), one written over keeping its mode; **removed in
  the space**: removed here when it is still the agreed content;
- **changed on both sides**: the version that **landed first** keeps the path, on every node; the node whose change came
  second keeps its own beside it as `<name>.conflict-<node>-<time><ext>` (its own node's name and the time it was kept;
  `-2`, … when taken; a copy of that content already there is the copy), takes the first version at the path, and says so
  (on the beat: `conflict: notes.md changed here and on alpha at once: alpha's landed first and takes the path, this
  node's is kept beside it as …`, and in `status`). A conflict copy is never published back. So no version a node saw land
  is ever replaced by one made without seeing it, and the version that lost the path stays where it was written. When both
  publications raced to home, home kept the second as its own conflict copy (Shared space: Conflicts): it stays on the
  shelf, and the node that made it settles it here as above. A file held here (refused, not carried) keeps its path, and
  the space's version is written beside it, named after the node and time of the revision that made it;
- **removed on one side, changed on the other**: the change is kept (written here, or published again).

- **cannot be written here** (a folder where the file goes; a file of the same letters in another case, on a disk that
  does not tell them apart): held as `cannot write here` with why, said once, warned of by doctor, tried again each beat
  without counting against its bound; a file changed between the sync's look and its write is simply the next beat's.

Every publication is based on the revision of the copy the sync decided on, never a later one a refresh brought
meanwhile: home then judges another node's change since as the conflict it is.

**Never a removal by mistake.** A folder that is not there while files were agreed (renamed, moved, its volume not
mounted), or a folder in it that does not read, is no removal: the sync of that role stops, says why (`status`: `last
sync: …`; doctor warns), and goes on once the folder reads again. A folder not there before anything was agreed is made
by the first file brought. **Too many removals at once** — more than half of the files agreed, at least 3, or more than
100 — are held back, none published: the files stay in the space and on the other nodes, and `status` and doctor say
`held: N of the M files agreed are gone from the folder at once …`. Put them back, or, if the removal is meant,
`zmina seat folder seed <role> --allow-removals` publishes them.

A sync does at most **200 files and 50 MiB** (read, published or written) a beat; the rest waits for the next, and
`status` says how many. A file is read again only when its size, modification time, change time or inode changed (an
edit that keeps the size and sets the modification time back, `cp -p`, `rsync -t`, is still seen). A sync cut short at any
step leaves what the next finishes: a file waits in the state under its publication's id before the journal takes it,
so one found in neither the journal nor the log was never queued and is made again (once); one that landed meanwhile is
read from the log; a file written here before the state said so is the agreed one at the next look (both sides hold the
same); a conflict copy already written is not written twice. A refused publication of the folder leaves the journal once
the state holds its refusal.

| Command | What it does |
|---|---|
| `zmina seat folder status [<role>] [--json]` | each seat folder of this crew on this node (or the role's): its folder and shelf, the files agreed and the revision, when it last synced, files waiting to publish (`rm` for a removal) and since when, files kept here and why (`refused, kept here`, `cannot write here`, `shelf full, kept here`, `not carried, kept here`), the conflict copies written here (whose version each holds, and whose took the path), how many wait past the bound, removals held back (`held: …`), what stopped the last sync; a folder not seeded here says it waits for its first seed (`seed_first` in `--json`) and how. A role not placed here, or whose folder is ignored, says so. Any role may run it. |
| `zmina seat folder seed <role> [--dry-run] [--allow-removals]` | sync the role's folder on this node now, whole, with no bound: publish what the space lacks, take what it holds, by the rules above (the first node seeds; the second's own seed then takes what it lacks and publishes what the space lacks, and a path both hold with other content keeps the first node's, the second's own kept beside it there as its conflict copy). `--allow-removals` publishes the removals the guard holds back. Prints what it queued, wrote and kept, then `waits for <home> (…)`. The first seed on a node releases its hold, and says so. `--dry-run` says what it would publish, write and keep (with
what `folder_skip` leaves out) and what the scan would refuse, and writes nothing (no journal, no state, no file), also while the space is not open here. Any role may run it. |

`zmina doctor` (placement) says, for each folder on the node, `analyst's folder analyst is one over alpha, beta, kept on the
shelf office/seats/analyst/ of the space: N files agreed`; warns when files have waited to be published for more than 10
minutes, of a folder that waits for its first seed here (with the seed command), of files refused, not writable here or held by a full shelf, of removals held back, and of a sync that stopped (a
folder gone or unreadable, a folder that is a link, a state that does not read); and says, without a warning, how many paths the folder does not carry by design.
