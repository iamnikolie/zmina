## Watches — detectors the ticker runs

A watch finds work and queues notes for the dispatcher; it never does the work (no agent, no budget
of its own). A scout (`task:`, below) makes a task instead of the note.
It is level-triggered: each run its source reports what is true now, as events
`{key, fingerprint, text, at?, url?}`, and zmina decides what is news. Note:
`<watch>: <text> <url>` — `[zmina] mrs: group/repo!12 — 4 new review threads (reviewer-x) https://…/12`.

```yaml
watch:
  mrs:                           # the name is the note's source
    kind: gitlab-mr              # gitlab-mr | exec
    every: 10m                   # at least 1m
    quiet: 10m                   # hold an event until it has not moved for this long (default 0)
    timeout: 2m                  # one run (default 2m)
    forget_after: 14d            # a key gone this long is forgotten (default 14d)
    renotify: 30m                # a noted key nobody acked is said again this often (default 30m, or every when longer; off; at least every)
    enabled: true                # false: skipped, state kept
    place: beta                  # only in a crew over nodes: the one node that runs it (default: home; Placement)
    baseline: true               # the first run records everything, notes nothing (default)
    gl_config: work              # gl profile: sets the host (gitlab.com or self-hosted)
    author: me                   # me = the token owner; or a username
                                 # reviewer: me — the MRs this user reviews instead (not both; see below)
    projects: [group/]           # path prefixes; empty = every project
    voices: reviewers            # reviewers | anyone — whose notes count besides the author's
    allow: [someone]             # more usernames counted as voices
    command: /agent              # author's instruction prefix; "" turns it off
    conflicts: true              # note merge conflicts of MRs that have a reviewer
    drafts: false
    info: false                  # also note new comments outside open threads
  reviews:                       # the other side: MRs where the user is a reviewer
    kind: gitlab-mr
    every: 10m
    quiet: 10m
    gl_config: work
    reviewer: me                 # me or a username; author: and reviewer: never in one watch
    projects: [group/]
    drafts: false
  ci-red:
    kind: exec
    every: 5m
    run: [my-detector, --json]   # argv, no shell (a leading ~/ is the home, see below); a string runs with /bin/sh -c
    dir: ~/somewhere             # default: the crew's dir
```

Rules, every kind:
- A key is noted when it is new or its fingerprint changed; the fingerprint is stored only once the
  note is queued (20 waiting: retried next run). A key back with the same fingerprint within
  `forget_after` is not news.
- **At least once.** A noted key waits on an ack: a note typed into a dispatcher that then compacted, or that was
  busy, is not lost. While the source still reports the key with the same fingerprint and nobody acked it, the
  first run once `renotify` has passed since it was last said (a minute's slack, so `renotify` equal to `every` is
  the next run) says it again (never while that earlier note, as it
  was queued, still waits to be typed): `mrs: group/repo!12 — approved https://…/12 (still pending since Mon 2 Nov
  11:55; ack: zmina watch ack mrs 'https://…/12')`. The wait ends with `zmina watch ack`, or with a task made since
  the note that carries it: its url as the task's `--url` or in its asked text, title or note (a markdown link's target
  too; a `#fragment` aside), never a longer url it starts; or
  its key as a whole word, `<watch>/<key>` always, the bare key only when it is structured (six characters at
  least, with `:`, `!`, `/` or `#`: `group/repo!12:review`, `disk:/data`) — a short key such as `main` is a word
  any task may say. A key the source stops reporting (merged, fixed) does not wait while it is gone; back with the
  same fingerprint before `forget_after`, it waits again from the same time (one empty run is no ack). A new
  fingerprint is news and waits anew. Keys a baseline recorded, keys noted while `renotify` is `off`, and keys
  noted by a zmina before acks never wait: with `off` a key is said once, as before, and is neither pending nor in
  the pack. Every waiting key is in the dispatcher's recovery pack (`watch_keys`, oldest first, each with its ack
  command) until it is acked.
- `quiet`: an event whose `at` is younger than `quiet` is held. If its news goes away first (key gone,
  or back to the stored fingerprint), it is dropped: event `watch-dropped key=… reason=gone-before-quiet`,
  shown in `watch ls`.
- A failed run (non-zero exit, timeout, a line that is not a JSON event, a network error) changes
  no key. After 3 in a row the dispatcher hears `<watch>: failing for 3 runs: <first error line>`
  once, and `<watch>: recovered` when it does. Stderr goes to tick.log.
- The source runs outside the state lock (a slow GitLab blocks no command); the diff runs under it.
  Two runs of one watch never overlap. A run that came due several times during sleep runs once.

`exec`: stdout is one JSON object per line, `{"key","fingerprint","text"[,"at" RFC 3339][,"url"]}`;
blank lines are skipped; exit 0 means "this is the whole current set". Env: `ZMINA_WATCH`,
`ZMINA_CREW`, `ZMINA_WATCH_SEEN` (a JSON file `{key: fingerprint}` of the stored keys),
`ZMINA_WATCH_DIR` (a cache dir it may write). PATH is the ticker's.
**`~` in a command given as a list.** A list runs with no shell, so zmina itself turns a leading `~/` (and a bare `~`) into the
home directory of the user running zmina, in the command and in every argument after it: `run: ["~/bin/check", "~/data"]` runs
`/home/<user>/bin/check /home/<user>/data`. Only that: `~user/x` stays as written, and so does a `~` that is not first
(`a~/b`, `--dir=~/x`). It is done each time the command starts, never when the file is read, and the file is not rewritten, so one crew
file serves two machines with different homes. A string goes through `/bin/sh -c`, which expands `~` itself. The same holds for
`notify:` as a list (its text, the last argument, is data and is never expanded).
Ready source: `contrib/disk-free.sh` (filesystems under a free-space threshold, `df -P`; the
fingerprint moves only when a breach starts or worsens by a step; its header has the watch entry
and the flags). Another: `contrib/cli-probe/probe.sh watch` (the doctor's warning that the installed
Claude Code is newer than zmina was tried with, held back while a live probe finds zmina reads the
release as it read the one before; its header has the watch entry).

`gitlab-mr` (through `gl --config <gl_config> api`): the author's open MRs (matched by user id).
Per MR, key `<project>!<iid>:review`: a thread counts when its last voice (the author, a reviewer,
`allow`, or anyone with `voices: anyone`; others are invisible) is not the author's own answer; it
triggers on an unresolved note or when its last voice is an author's command (`/agent …`, any
thread, resolved too). Only notes newer than the last one noted count; info-only activity is noted
only with `info: true`. Key `<project>!<iid>:conflict`: once per (MR head, target head) pair. An MR
whose `updated_at` did not change is not re-read; its conflict still is.
**The author's own replies must never start with the command prefix** — seats that reply as the
author would wake the watch themselves.

`gitlab-mr` with `reviewer:`: the open MRs where the user is in `reviewers` (by user id); `projects`,
`drafts`, `voices`, `allow`, `quiet`, `baseline`, `forget_after` and the `updated_at` cheap path as
above; `command:` and `conflicts:` do not apply (a warning if set). Keys per MR:
- `<project>!<iid>:requested` — the user has left no note or approval since the latest
  "requested review from @user" (or ever). Fingerprint: user id and that request, so a re-request is new.
- `<project>!<iid>:answered` — in an unresolved thread the user is in, after the user's last note
  there, the MR author wrote (anyone with `voices: anyone`; `allow` too); or a note after the user's
  last note or approval @-mentions the user. Only notes newer than the last one noted count.
  Fingerprint: the newest such note.
- `<project>!<iid>:pushed` — commits were added after the user's last note or approval.
  Fingerprint: head SHA, so once per SHA.

The keys of one MR noted in one run fold into one note:
`reviews: group/repo!12 — author answered 3 threads, pushed 2 commits since your review https://…/12`.

### Scouts — a watch that makes tasks

A watch with a `task:` block is a **scout**: what its source finds becomes a task through the routes, with no dispatcher
in between. The source stays the gate and runs no model: it prints nothing when there is nothing to do (the usual case),
and only its news costs a seat's turn.

```yaml
watch:
  dev-errors:
    kind: exec
    every: 1h
    baseline: false              # errors there at the first run are news too
    run: |                       # the gate: distinct error lines in the last 5000 lines of the log
      errs=$(tail -n 5000 /var/log/acme/api.log | grep ' ERROR ' | cut -d' ' -f4- | sort -u)
      [ -z "$errs" ] && exit 0
      n=$(printf '%s\n' "$errs" | wc -l | tr -d ' ')
      fp=$(printf '%s' "$errs" | shasum | cut -c1-12)
      printf '{"key":"api","fingerprint":"%s","text":"%s distinct errors in the api log"}\n' "$fp" "$n"
    task:
      asked: Look into the new errors in the api log. Fix what is ours; for the rest say whose it is.
      repo: ~/work/api             # what the routes are asked with, and the task made with: as task new's flags
      worktree: true
      kind: code
      criteria: [each new error is fixed or said to be someone else's]
  go-deps:
    kind: exec
    every: 24h
    dir: ~/work/api
    run: |                       # the gate: direct dependencies with a newer version
      ups=$(go list -u -m -f '{{if and .Update (not .Indirect) (not .Main)}}{{.Path}} {{.Version}} -> {{.Update.Version}}{{end}}' all | sed '/^$/d')
      [ -z "$ups" ] && exit 0
      fp=$(printf '%s' "$ups" | shasum | cut -c1-12)
      n=$(printf '%s\n' "$ups" | wc -l | tr -d ' ')
      list=$(printf '%s\n' "$ups" | paste -sd ';' - | sed 's/;/; /g')
      printf '{"key":"go-deps","fingerprint":"%s","text":"%s direct dependencies have updates: %s"}\n' "$fp" "$n" "$list"
    task:
      asked: Update these dependencies on their stable line; make test and the linter stay clean.
      role: dev                    # a seat by hand: the routes are asked all the same, as task new <role> asks them
      repo: ~/work/api
      worktree: true
      memory: notes/go-deps.md     # default scouts/<watch>.md beside the crew file
      pause_after: 5               # default 3; off never pauses
      class: normal                # its tasks' class against the plan's pace (default background; Limits: Class)
```

`task:` keys: `asked` (needed: what the seat is to do; the run's news follows it), `title` (default `<watch>: <news>`),
`role` (a seat by hand, never the dispatcher; without it the crew file needs `routes:`), `repo`, `worktree`, `project`,
`kind` and `criteria` (as `task new`'s `--repo`, `--worktree`, `--project`, `--kind` and `--criteria`), `memory`,
`pause_after`, `class` (`urgent`, `normal` or `background`, the default: see Limits: Class). Any kind may have one; `exec` is the usual gate.

- **One run, one task.** Everything a run notes goes into one task (`--route`, or the role), its asked text `<asked>`, a
  blank line and `<watch>: <text> <url>`: several events are joined by `, `, each with its own url, and the first url is
  the task's `--url` (the title leaves the urls out). It is handed to the seat at once when it is up,
  and a seat that is down is started on it with `reconcile: assign`, as any task. The tick log says `dev-errors: T-12 for
  api`; the log has `scout-task`. Nothing is noted to the dispatcher and nothing waits on an ack (`renotify` does not
  apply). The task keeps `scout: {watch, memory, text}` and `task show` prints `scout: <watch> · memory <path>`.
- **One task at a time.** While a task the scout made is open or waiting, its gate does not run. A run by hand then keeps the
  news for later: `not queued, retried next run: … T-12 of this scout is still open`. The stored fingerprints move only when
  a task is made, so what was found meanwhile is news at the first run after the task closes.
- **Memory.** The scout's memory file is read when its task is made and travels in the task (`task.scout.text` in the packet,
  the first 16 KiB; a file not there yet is an empty memory). The packet tells the seat to read it first and to rewrite the
  file before it closes the task: what it checked, what it ruled out, what to look at first next time. A gate may read it
  too (its path is fixed: `memory`, or `scouts/<watch>.md`).
- **Pause on empty closes.** A task the scout made that someone closes with `zmina task drop` counts as closed with nothing;
  one closed `done` ends the row; a parked one, and one zmina dropped itself because its worktree could not be made, are
  passed over. When the scout's last `pause_after` tasks were closed with nothing, it is paused: its gate does not run, the
  dispatcher hears once `<watch>: paused: its last 3 tasks were closed with nothing (T-9, T-7, T-4); zmina watch resume
  <watch> runs it again` (event `watch-paused`), and `watch ls` shows it. A notice the dispatcher's queue refuses (20 notes
  waiting) is tried again each beat until it is queued, and said once. `zmina watch resume <watch>` sets those closes
  aside (event `watch-resumed`); in a crew over nodes it runs on the node the watch is placed on, and is refused elsewhere.
  A scout that finds nothing never pauses.
- **A task that cannot be made** (no rule matched, the routes say another crew's, the seat is on another node, the worktree
  failed) is noted to the dispatcher instead, so the news reaches someone: `dev-errors: 2 distinct errors in the api log
  (scout: no task made: …)`; event `scout-failed`.
- What zmina keeps of a scout beyond the watch's state is `scouts/<watch>.json` beside the crew file (when it was last
  resumed, which pause was said); the memory file is the seat's.

| Command | Does |
|---|---|
| `zmina watch ls [--json]` | each watch: kind, every, last run (ok/failed), next, keys, held (the quiet window), pending (keys waiting on an ack, listed under the table with since when), last 5 notes and drops. `--json`: `pending` is held, `unacked` and `waiting` the keys waiting on an ack. |
| `zmina watch run <name>` | one run now. `--dry-run`: every event with its fate — `note` / `renote` (said again, unacked) / `dup` / `quiet Nm` / `baseline` / `info-off` / `dropped` — nothing written. |
| `zmina watch ack <name> <key\|url>... \| --all` | the dispatcher has the note: end the wait of a key, of every key whose note carried that url, or of all; they are not said again until their fingerprint changes. A target that names no waiting key fails the call, and nothing is acked. |
| `zmina watch baseline <name>` | record what the source reports now, note nothing. |
| `zmina watch forget <name> [key]` | drop stored fingerprints, so the next run notes them again. |
| `zmina watch resume <name>` | a paused scout runs again: the tasks it made that were closed with nothing so far no longer count. |

Watches are edited by hand in the crew file. A run that found nothing new is logged once a clock hour (and
after a failed run), one that found something every time. Log events: `watch-run`, `watch-noted`, `watch-renoted`,
`watch-ack`, `watch-dropped`, `watch-failed`, and a scout's `scout-task`, `scout-failed`, `watch-paused`, `watch-resumed`
(role `watch:<name>`: `zmina log --role watch:mrs`).

