## Seat folder — one folder over a role's nodes

A role placed on two or more nodes (a twin, a roamer, or a copy on each) has its files where its `dir` is on each node, and
each node's are its own. **`folder: <path>`** on the role makes one folder of them: the same path under the role's `dir` on
every node of its place (`analyst/` under `/srv/acme` on one node, under `/Users/alex/acme` on another), kept the same
through the organization's shared space (Shared space). What a copy writes there reaches the other nodes by itself, at
their beats; nothing is ever lost: a file both sides changed is kept twice.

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
whole), a file over the space's 20 MiB, an archive or compressed file (by its name or its first bytes). **Refused**, kept on
the node, listed with the rule, said once on the beat and warned of by `zmina doctor` until it changes: a file the scan
finds a secret in (the rule and the line, never the value), a name the space's path rules refuse, a file home refused.
**Shelf full**: a file that would take the shelf past `folder_max` (or the space's budget, whichever is less: the files
the copy holds there, home's conflict copies included, and what waits to land) is not published, kept, said once, and
warned of by doctor; it goes when there is room (a file removed, a bigger `folder_max`).

**The sync.** Each beat of the crew, on each node, after the space's refresh (or with the copy as it is, when the beat
does none), syncs the folder of each role placed on the node, one role at a time under its lock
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
- **changed on both sides**: this node's file stays at its path and is published over the other; the other side's is
  written beside it as `<name>.conflict-<node>-<time><ext>` (the node and time of the revision that made it; `-2`, … when
  taken; a copy of that content already there is the copy), and never published back. When both publications raced to
  home, home kept the second as its own conflict copy (Shared space: Conflicts); the node that made it settles it as
  above, and once the path holds that content again the sync removes home's copy. The other version is still in the
  space's history and in the copy beside the file: nothing is lost;
- **removed on one side, changed on the other**: the change is kept (written here, or published again).

A sync does at most **200 files and 50 MiB** (read, published or written) a beat; the rest waits for the next, and
`status` says how many. A file is read again only when its size or modification time changed. A sync cut short at any
step leaves what the next finishes: a file waits in the state under its publication's id before the journal takes it,
so one found in neither the journal nor the log was never queued and is made again (once); one that landed meanwhile is
read from the log; a file written here before the state said so is the agreed one at the next look (both sides hold the
same); a conflict copy already written is not written twice. A refused publication of the folder leaves the journal once
the state holds its refusal.

| Command | What it does |
|---|---|
| `zmina seat folder status [<role>] [--json]` | each seat folder of this crew on this node (or the role's): its folder and shelf, the files agreed and the revision, when it last synced, files waiting to publish (`rm` for a removal) and since when, files kept here and why (`refused, kept here`, `shelf full, kept here`, `not carried, kept here`), the conflict copies written here, how many wait past the bound, what stopped the last sync. A role not placed here, or whose folder is ignored, says so. Any role may run it. |
| `zmina seat folder seed <role> [--dry-run]` | sync the role's folder on this node now, whole, with no bound: publish what the space lacks, take what it holds, by the rules above (the first node seeds; the second's beat, or its own seed, then takes what it lacks and publishes what the space lacks, and a path both hold with other content keeps the second node's with the first's beside it as its conflict copy). Prints what it queued, wrote and kept, then `waits for <home> (…)`. `--dry-run` says what it would publish, write and keep and what the scan would refuse, and writes nothing (no journal, no state, no file), also while the space is not open here. Any role may run it. |

`zmina doctor` (placement) says, for each folder on the node, `analyst's folder analyst is one over alpha, beta, kept on the
shelf office/seats/analyst/ of the space: N files agreed`; warns when files have waited to be published for more than 10
minutes, of files refused or held by a full shelf, and of a sync that stopped (a folder that is a link, a state that does
not read); and says, without a warning, how many paths the folder does not carry by design.
