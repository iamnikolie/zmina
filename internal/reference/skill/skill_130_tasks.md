## Tasks — the work ledger

One file per task in `~/.zmina/tasks/T-<n>.json`. States: `open` (handed, in work), `waiting`
(the role waits for the owner; it stays up), `done`, `dropped`, `parked` (moved to the later list,
`later: "L-15"` in its file, shown `parked L-15`; a task made while the crew file has routes also keeps `route:`, below). "Active" = open or waiting (and a
state this zmina does not know, so nothing runs over it). The first name of `waiting`,
`waiting-<owner>`, is still read and accepted. A new task is numbered above every `T-<n>.json` in the
directory, readable or not, and never replaces a file; `task ls` and `doctor` name damaged files. A task file
that does not read is in no list and holds no role: the ticker logs `unreadable` (with the task's id and why) and
signals the dispatcher `zmina: files that do not read, so they are in no list and hold no role: tasks/T-5.json; …`
(one signal a beat for every file found since the last, ten named and the rest counted). Each breakage is logged and
told once; a signal queue that is full leaves it untold until it has room; a file that reads again is forgotten.

| Command | Does |
|---|---|
| `zmina task new <role> <asked...>` | a role placed on another node (or `<role>@<node>`, one node's copy): asks that node (Placement); else record a task; prints `T-14 · dev` (a role with `instances:`: a free instance takes it, `T-14 · dev#2 (…)`; Routes, Instances). A running role also gets its handoff packet queued for explicit acceptance, delivered at once when it can take it (else with the beat); it is not restarted nor its working directory changed. A role that is down is not started: stderr names the `zmina --crew <file> up <role> --task T-14` that starts it on the task, and if the task still sits there unaccepted after 5 min the ticker tells the dispatcher once (`<role>: down, has not taken T-14; zmina --crew … up …`, once per task, dropped once the role is up or the task taken; not while it sleeps or the shift is stopped). `--repo <name or path>` (a name is a directory under the crew's dir), `--note`, `--title "<short plain sentence>"`, `--project <name>`, `--url <live thing>`, `--ref <key>` (repeatable: what the work is about, see What the work is about), `--budget <dollars>` (what it may cost, see Usage), `--criteria "<one line>"` (once for each criterion, see What done means), `--check "<command>"` with `--check-timeout 10m`, `--check-commit` and `--check-env-rc <3-255>` (the command closing it as done runs, see What checked means; the owner and the dispatcher only, and the task needs `--worktree`), `--loop` (loop work: not made while the role's plan is ahead of the weekly pace, see Limits), `--class` (Limits), `--wait <duration>` (ask and wait: holds until the task is closed and prints its result, see Ask and wait), `--json`. With `routes:` the routes can pick the role (`--route`) and each task keeps their answer (see Routes). `<crew>/<role>`: refused, naming the `tell` (Organization). |
| `zmina task new --route [--kind k] [--repo r] [--project p] [--after T-n] [--of T-n [--rereview] \| --branch b] <asked...>` | the role is left out and the crew file's routes pick it (`zmina route` takes the same flags, see Routes; `--kind review --branch b`: a review of a whole branch at its head now, see Review): prints `T-15 · dev2 (rule 6: claude 7d 41% < codex week 50%)`. Nothing is made when no rule matched or the answer is another crew's (`tell`): the error says so, and the task is made by hand with `zmina task new <role> …`. A role down is not started, as above (a copy `dev#2`: `up dev --as 2 --task T-15`). |
| `zmina task new <role> [--because "<why>"] <asked...>` | a role picked by hand, with the routes' answer kept beside it (see Routes). `--because` says why it is not the routes' pick; optional unless the crew file has `route_override: required`. Without `routes:` it does nothing. |
| `zmina task new <role> --repo r --worktree <asked...>` | also gives it its own git worktree `~/.zmina/worktrees/<repo>-T-14` on a new branch `zmina/t-14` (`zmina/<crew>-t-14` for a named crew) from the repo's current branch (`--base` another). The role works there, never in the repo's checkout. The task is written before the worktree is made: if git fails, it stays as `dropped` with the error in its note. |
| `zmina task ls [<node>/<crew>] [--all] [--role r] [--json]` | active tasks (`--all`: closed too); with an address, that crew's (see `zmina ls <node>/<crew>`). |
| `zmina task show [<node>/<crew>] <id> [--full]` | one task: what was asked and its latest note (each cut at 300 characters), its criteria when it has some (a `criteria (set by …):` block, numbered, whole), the check closing it as done will run (`check:`), or for a closed task the check that ran (`checked:`, with its output under `--full`) or that it was closed past it (`unchecked:`), its handoff (with its hand-out number), late reports (`late:`), `brief:`, result and checkpoint in one line each (revision, time, the summary's start), its cost line (see Usage) and its last 8 events, one line each. `--full`: the asked text, note, result and checkpoint whole and the last 20 events. Ids: `T-14`, `t-14` or `14`. |
| `zmina task set <id> [state] [--on <who>] [--note …] [--role r] [--title …] [--project …] [--url …] [--ref …] [--unref …] [--budget …] [--class …] [--criteria …] [--check …]` | change state, note, title, project, url, budget or class (`-` clears one), or hand it to another role. `--ref <key>` adds a ref, `--unref <key>` takes one away (each repeatable); a change of only refs that finds them as asked already writes nothing and prints `T-1 · refs as asked already`, exit 0. `--criteria "<one line>"`, repeated, replaces the task's criteria; an empty `--criteria ""` alone clears them. `waiting --on <who>`: it waits on a role or a person, off the owner's todo (`--on -`: on him again); `--on T-<n>`: on that task; its close opens it again and tells its seat and the dispatcher. Any other state clears it. `--check "<command>" [--check-timeout 10m] [--check-commit] [--check-env-rc 3]` gives the task its own check, `--check -` clears it (the owner and the dispatcher only; set it before closing, not with it; see What checked means). A change of only the note and the state (`open`, `waiting`, with `--on`) by the task's own role (or its copy `dev#2`) keeps a checkpoint that was current right before it current; any other change voids it (Checkpointed release). |
| `zmina task done <id> [--no-review]` / `task drop <id>` | close it (`--no-review`: the dispatcher's close makes no review, see Review), and print its cost line when turns are found for it; closed by a role, the dispatcher gets a signal with the note (see results). Refuses while its worktree has uncommitted changes (`--force` closes anyway; the worktree stays). `done` also refuses a task that has criteria and no saved result (`task result`, or `done --result <file>`); `--force` closes it anyway. `done` (and `task set <id> done`) on a task with a check runs it first and refuses the close when it fails or times out: exit code 4, the end of its output in the message, the task stays open; a check that could not run at all (the shell's 126 or 127, a shell that did not start, or the check's `env_fault_rc`) is no failed check: exit code 6, the task stays open (see What checked means). Closing, or any change, from a session that does not hold the task's hand-out is refused as a late report: exit code 5, nothing changes (see Late reports, under Task results). Done again with nothing new: `… done already`, exit 0, no event, no line. A dropped task is not closed as done (`--force` too) nor given a result: reopen it first; `drop` takes its waiting packet out and tells a seat that has it (A dropped task, under Task results). |
| `zmina task after-merge <id> ["<command>"] [--window 24h] [--deploy <name>] [--clear] [--handoff <id>]` | a check the ticker runs once, with no model, a while after the task's branch is merged; a failure makes a new task for the same role (see After merge). Without a command it shows it. |
| `zmina task land <id> --into <branch> [--handoff <id>]` | from the task's worktree, the branch merged in and verified: moves the branch (`next`) to HEAD only from the commit it read; refused, nothing moved: `--into main` (merged by hand after the batch rule); the branch not in HEAD, already at HEAD, moved since, checked out, missing; another repository; not the task's worktree; a dropped, parked or landed task, or done with its closing check not at HEAD; a late hand-out; a caller not the task's role, dispatcher or owner. Records `landed: {into, commit, prev, at}` (event and `task show` line `landed`); |
| `zmina task reached <id> <commit>` | a squash's landing, by hand (Where the work reached main) |
| `zmina task park <id> [--note "<what remains>"]` | move an active task to the later list: a new `L-n` with what remains (default: the task's title), note `from T-48 (designer)`, and the role and its conversation (the running one, else its last) for `later take --resume`. The task closes as `parked L-n`; its worktree stays as it is. `task set <id> parked` is refused: parking goes through here. Prints `T-48 · designer · parked L-15`, then its cost line. |
| `zmina task gc [--dry-run]` | remove worktrees and branches of closed tasks once clean and merged into their base. A base that no longer exists (a task started on another task's branch, which went when that one was merged and swept) is no git failure: the branch is judged by the repository's main line instead (the branch `origin/HEAD` names, `main`, `master`, as they exist), merged when it is in one of them; in none, it is kept as `base gone` (`branch zmina/t-5 is not merged: its base zmina/t-4 is gone, and the branch is not in main`), the work is never judged merged by a line it is not in. `--force` also removes dropped tasks' unmerged branches and uncommitted changes, the only thing zmina does that throws git work away (`task drop` and `done --force` leave the worktree and branch as they are, and `rotation abort --force` touches no git state): first the work is kept in git, the commits the base lacks on a branch `zmina-preserve/<id>-<tip8>` (for the task's branch, and for the worktree's HEAD when it is elsewhere), the uncommitted changes (tracked and untracked, not ignored) as a commit over the worktree's HEAD under `refs/zmina-preserve-dirty/<id>-<tree8>`, named by the snapshot's tree so that keeping the same changes again is the same ref. They are found by comparing trees, not by `git status`, so a `status.showUntrackedFiles=no` in the user's config hides nothing; the snapshot is made with a temporary index and plumbing (`git add -A` into `GIT_INDEX_FILE`, `commit-tree`, `update-ref`) so the worktree's own index and files, other worktrees and the shared stash stack are not touched. What lives in the worktree's own index alone (a file staged then deleted from the disk, an ignored file added with force, a staged version since edited) is kept too, when its tree is neither HEAD's nor the files', as a second commit under `refs/zmina-preserve-dirty/<id>-index-<tree8>`; the index is read from a copy, never touched. The output says where each is and how to restore it (`git -C <repo> worktree add <dir> <branch>`; `git -C <repo> worktree add --detach <dir> <ref>`), and the event log has `work kept before removal`. A task whose work could not be kept is not removed: it is a kept line that says why, until `--no-preserve` (only with `--force`) removes it anyway. That is so for the base being gone, a name taken, git failing, an index with conflicts, a path that cannot be read, and what a snapshot of the parent does not hold: a nested git repository, a submodule at a commit HEAD does not record or with uncommitted changes; the line names the path. A repository that merely has submodules, uninitialised or clean, is preserved. Only a directory that is gone means nothing to keep: one that exists and is not the checkout git sees there is refused, and the worktree is found by file identity, not by the spelling of its path (case, Unicode form, symlinks). `--dry-run` says the work would be kept first. Nothing prunes the kept branches and refs (delete by hand: `git branch -D`, `git update-ref -d`). Tasks whose repository is no longer at the path they record (moved, deleted) are one plain line for each repository, `repository moved or gone: <path>, N closed tasks`, not a git error for each: git cannot say whether their work is merged, so a worktree directory that exists stays (point the records at the new place with `task relocate`). `--drop-gone` also drops the worktree record (worktree, branch and base) of a done or dropped task whose repository and worktree directory are both gone: nothing is left to lose, and the record stops being listed. The lock is held per removal only; a changed task waits for the next run. A last line counts what was removed, dropped and kept. |
| `zmina task for <ref> [--active] [--json]` | the task that holds a ref (`task new --ref`, `task set --ref`) or has it as its `--url`: the active one changed last, else (none active) the closed one changed last, a tie to the higher number. Prints `T-1 · dev · open · <title>`; `--json` the task as `task show --json`; `--active` only an open or waiting task. None holds it: exit code 2 (`no task holds <ref>`); any other failure is 1. |
| `zmina task relocate <old-repo-path> <new-repo-path> [--dry-run]` | a repository moved: every task record (closed and open) whose repo is `<old-repo-path>` gets `<new-repo-path>`, which must be the top level of a git repository (refused otherwise). Only the repo field is rewritten, each record through the task store; an event `relocate` carries the count. Then `git worktree repair` runs in the new repository (one minute at most) and what it said is printed, so worktrees that stayed in `~/.zmina/worktrees` find their repository again. Nothing is deleted. `--dry-run` prints each task that would change and what would run. `task gc` then judges the tasks in their repository's new place. |

`task new`, `ls`, `show`, `set`, `done`, `accept`, `checkpoint` and `result` end their `--help` with working examples
(`T-1`, `alex` as placeholders), the forms roles got wrong most: `task set T-1 waiting --on alex` (the state is the word
after the id; there is no `--state`), `task done T-1` (the id only; the report is `task result`; `--verdict` is for a
review task zmina made), and for `task checkpoint` and `task result` the JSON skeleton with one string for each section
of the role's handoff shape (`zmina task handoff T-1 --json` shows it; the default one is in Gotchas, Role-shaped
handoffs). A test runs each example line through its command's parser.

**Ask and wait.** `zmina task new <role>[@<node>] "<question>" --wait 10m` asks a helper and gets the answer back in the same
command, in the same turn: it files the task exactly as without `--wait`, then holds until the task is closed (`done`, `dropped`
or `parked`) or the wait runs out, and prints the answer on stdout and exits 0. The answer is the task's result, each section that
says something whole and named in the order of the role's shape (`summary:`, `done:`, ...; what `zmina task result <id> --full` shows),
else the note the task was closed with; a task closed with neither prints nothing and says so on stderr, one closed any way but
`done` says so on stderr (`T-1 on beta was dropped, not done`) and still exits 0, with its note, if any, on stdout. Everything else
the command says (`T-14 · dev`, `queued …`, a role that is down) goes to stderr, so stdout is the answer and nothing else, and
the wait itself is one line on stderr when it starts (`waiting up to 10m0s for T-14 to close (Ctrl-C stops the wait, the task stays
as it is)`), nothing for each look. The default is no wait (`--wait 0`); the longest is `30m`, and a duration is not given with
`--json` or `--loop` (nothing to print, or no task to wait on). The caller sets its own timeout above the wait when it runs the
command through a tool that has one.

- The wait holds no lock: it looks at the task's file (or, for a task on another node, at the record this node keeps of the
  request, below) at once, then after 2 s, 4 s, 8 s, 15 s, and every 15 s after, and sleeps in between, so a `task done`
  run meanwhile by the helper or the owner takes the state lock as always. Ctrl-C (or SIGTERM) ends the wait with exit code 130;
  nothing is closed, dropped or changed: the task is as it was filed, and its result is read later as any.
- **It runs out**: exit code **124** (what `timeout` and `rules wait` say), nothing on stdout, and on stderr `no answer in 10m0s:
  T-14 is still open with dev; T-14 stays as it is; read it when it closes: zmina task result T-14 --full (zmina task show T-14 for
  where it is)`. The task is as it was; the helper goes on with it. Any other failure is exit 1: a refusal before anything is filed
  (below), or the far node's refusal of the request (`analyst on beta refused the task, so none is made: <why>`), or a task file
  that does not read.
- **Refused before anything is filed**: a task given to the caller itself (`--wait: dev would wait for its own task, and nothing
  else is there to close it`; a role cannot close the task it waits on while it waits), a wait over 30m or below 0, `--json`, `--loop`.
  A role that is down is not started for the task (see above): the wait would run out, so start it first.
- **A helper on another node** (`task new analyst "..." --wait 10m` as `dev` with `analyst` placed on beta; `analyst@beta` the same):
  the request goes as any task for a role on another node (Placement), with `wait` in it, and the command waits on the record of it
  that this node keeps: beta's receipt names the task (`T-1`), and the closure that beta's ticker reports back (a beat after
  the task closes) carries the answer, the result or the note as above, cut to 12000 bytes: a longer one ends in `[cut: N more
  bytes; the whole one: zmina task show beta/T-1 --full]`, and a closure whose own gist leaves no room for even that carries none.
  Between looks the command runs a short round with that node (at most 10 s, 15 s after the last one ended), as `task new` does to
  hand the request over, so it does not wait for the ticker's next. That round takes no sync lock and does not stamp the node's last
  sync, so the ticker's own round (every 50 s, for every peer and crew of the node) is neither skipped nor late for a wait. A node
  this one has no address for (reached only through a relay) gets a round with each peer that has one, the first at once; a round
  that keeps failing is said once on stderr (`the rounds with beta keep failing (…)`), and the answer then comes only with the
  ticker's sync, if that reaches it. The answer travels only back to the role that filed the task, in the closure's outcome it
  already gets (Placement), and is kept with the request for a year after the task closes: a wait that ran out reads it later with
  `zmina lines receipts show <request id>` (an `answer of that closure:` block under `done reported by destination`; a task
  reopened on beta is not reported until it closes again, and the block is still the earlier closure's), or the owner's read
  `zmina task show beta/T-1 --full`. A request without `--wait` carries no answer, and a beta older than this build
  refuses a request with `wait` in it, with its reason: nothing is waited on. The task's ordinary outcome lines
  (`beta T-1 result ready: …`, `beta T-1 done: …`) still come to the role's queue as ever.
- Use: a main agent asks its helper on another machine, and the answer is in the command's output, in the same turn:
  `zmina task new analyst@beta "How many rows has the sales table? The number only." --wait 10m`; a helper on this node the same
  without `@beta`. It is for questions and short jobs; work that takes hours is filed without `--wait`, and its result comes as a line.

**`task accept` waits for the submission record** (its refusals, and the rest of acceptance: Gotchas, Explicit task
acceptance): A packet whose submission zmina has not recorded yet (its beat has not seen the line typed) is no mismatch:
`task accept` asks again every second for up to 30 s, holding no lock between tries, then fails with the same words and
how long it waited; a session recorded that is not the live one fails at once.

**A result with wrong sections** (`task result T-1 --file result.json`; Gotchas, Task results, has the command): the
refusal names every unknown and every missing section at once and lists the role's sections in order, as `unknown
section "criteria"; missing "done", "artifacts"; the sections are: summary, done, artifacts`.

**Daily sweep.** `worktree_gc: daily` in the crew file has the ticker run `zmina task gc` (never `--force`) at most
once every 24 h: closed tasks whose branch is merged and worktree clean lose theirs, nothing else. (What a task left
outside its worktree, a container or a stand named after it, is `cleanup:`'s, see Cleanup.) The beat claims
it and spawns `zmina _worktree-sweep` (output to the ticker's log, one pass at a time), with no deadline: a
hung git call ends after a minute, its task kept, and the pass goes on. It locks per removal only. Each removal is a
`worktree removed` event; the pass ends on a line and a `worktree-sweep` event counting removed and kept, by why; a
moved repository is one line (`worktree sweep: repository moved or gone: <path>, N closed tasks`) and one event. A task whose
base branch is gone (a stack's lower task, merged and swept) is judged by the repository's main line (see `task gc`): in
it, its worktree goes as any merged one; in none, it is kept and said once, a line and an event naming it
(`worktree sweep: kept T-5: branch zmina/t-5 is not merged: its base zmina/t-4 is gone, and the branch is not in main; it needs a hand`),
then only counted in the day's summary (`1 base gone`), never a line each day. It
never drops a worktree record (`task gc --drop-gone` is by hand); `zmina doctor` shows the last sweep. Default off.

**What the work is.** `--title` is the work in one short plain sentence in the owner's language ("Landing page —
rework"), `--project` the project or product it is for (default: the repo's directory name), `--url` the live thing
to look at. The ui page is built around them; without a title it shows the start of the asked text. The dispatcher
gives every task a title when it records it.

**What the work is about.** `--ref <key>` (repeatable on `task new`; `task set --ref`, `--unref`) names a thing the work
is about, so that what comes later of it reaches the task that knows it: an MR, an issue, a question card, a chat thread.
A ref is one word (no spaces), at most 300 characters, kept as `refs` in the task's file (a list of strings; a file
without the key reads as before), each once, in the order given. zmina never reads it: it matches exactly, so a crew
spells each kind one way and writes it down, as `acme/shop!12` for an MR, `ISS-7` for an issue, `Q-3` for a question,
`chat:<channel>/<ts>` for a thread. `zmina task for <ref>` finds the task (above); a watch script routes a note with it:
the holder found, `task new <role> --after <holder> --ref <ref> …` (or a note to the holder's seat), else a fresh task. A
change of refs alone by the task's own role keeps its checkpoint current, as a note does (Checkpointed release). A check
after merge that fails makes its new task with the same refs. Refs do not cross nodes: a task asked of a role placed on
another node refuses `--ref` as it refuses `--url`, and `task for` reads this node's tasks only.

**What done means.** Without criteria, a task is done when its worker says so. `task new … --criteria "<one line>"`
(the flag once for each criterion; `task set <id> --criteria …` replaces the list, an empty value clears it) records
what must be true for it to count as finished, as `criteria` in its file (a list of strings; a file without the key
reads as before). The handoff packet carries them in its task and in its instructions: "Done means every criterion
below holds; in your result say for each whether it holds and how you checked.", then the numbered list; a task
without criteria gets the packet it always had. zmina does not read the result against them: the worker says in
its result for each one whether it holds and how it checked, and whoever reads the result judges. What zmina does
enforce is that there is one: `task done` on a task with criteria and no saved result is refused (`--force` closes it
anyway). A packet already handed is not refreshed by `task set --criteria`; `task handoff <id> --queue` hands the
current one.

**What checked means.** A task with a worktree can have a check: a shell line zmina runs itself when the task is
closed as done, in the task's worktree. It is the crew file's `done_check` (a command line, or `{run, timeout,
commit, env_fault_rc, nothing_rc, turn, wait}`; `off`, `none` or nothing is no check; a key it does not know is an error), or the task's own, which replaces
it: `task new … --worktree --check "make test"` or `task set <id> --check "make test"` with `--check-timeout` (10m by
default, 30m at most) and `--check-commit` (the branch also has a commit of the task's own) and `--check-env-rc` (an exit status, 3 to 255, that the check
uses to say it could not run its own tests: see below); `--check -` on `set` clears
the task's, `--check true` is a task with nothing to check. A command is one line of plain text: a line break, tab,
escape sequence or other control character (a bidirectional override, a zero-width character) in it is refused, and a
stored command is shown as plain text everywhere. A task with no worktree has no check, and a crew's `done_check` does
not reach it. Only the owner and the dispatcher set a task's check or close a task past one: a role cannot make its own
`task done` run a command it chose, and so a worker cannot `--force` a task that has a worktree once the crew has a
`done_check` (it asks the dispatcher). The role is `$ZMINA_ROLE`, as everywhere in zmina: a process that does not say
who it is passes as the owner, and anyone who can write the task's file can write a check into it, so this keeps a
worker from doing it by mistake, it is not a wall. A zmina that a check itself starts has no owner's hand at all: the
check's environment has `ZMINA_IN_CHECK=1`, and a zmina that finds it set sets no check and forces past none, whatever
role it says it is.

`task done <id>` (and `task set <id> done`) does it in three steps. First it reads the task and its worktree and refuses
what the close would refuse anyway, before anything runs: an argument that is no good (a `--check` with the close, a bad
`--budget`), a worktree with uncommitted changes, a task with criteria and no result, and `--check-commit` for a branch
with no commit of its own; a task that is done already is closed again with nothing run. A check wants a commit of the
task's own when the branch has one beyond its base, or, for a branch its base already has (merged), one since the commit
the worktree was made at, which the task keeps as `fork` (a task made before that is read from the branch's reflog; where
neither says, a merged branch is taken to have had commits, so there the rule asks for nothing). Second it runs
`/bin/sh -c <command>` in the worktree with no lock held (the state lock is taken only to read and to close): stdin is
closed, the command is the leader of a session and process group of its own, with no controlling terminal, which is killed
when it ends or the timeout passes, and also when zmina gets an interrupt, terminate, hangup or quit signal (the task then
stays open and the check is reported as interrupted, not as failed: nothing is known of it). Third it closes, but only if
the task, its hand-out (see Late reports), its worktree's commit and the check in force (the task's, or the crew's) are still
the ones it ran with: if any moved meanwhile the close is refused and the command is to be run again. The first step
also refuses a session that does not hold the task's hand-out, before anything runs, and the third does it again. A check that exits 0 and leaves files behind in
the clean worktree has failed: it names up to five of them (remove them, or have git ignore them), as the task could not
close over them.

The command gets the environment of the zmina that runs it, less what zmina keeps from roles' sessions (`$ZMINA_ROLE`,
`CLAUDE_CONFIG_DIR`, tmux's and the terminal's variables) and less the variables whose names look like secrets: a name
with one of these as a part (between underscores), ending in `TOKEN` or `_KEY`, or `KEY` — `TOKEN`, `SECRET`,
`PASSWORD`, `PASSWD`, `PASSPHRASE`, `PASS`, `PWD`, `PAT`, `AUTH`, `AUTHORIZATION`, `CREDENTIAL(S)`, `COOKIE(S)`,
`API(_)KEY`, `ACCESS(_)KEY`, `PRIVATE_KEY`, `DSN` (last) — but not `SSH_AUTH_SOCK`, `PASSWORD_STORE_DIR`, `*_ASKPASS`,
`GOPRIVATE`, `GONOSUM*`, `GONOPROXY`, `TOKENIZERS_PARALLELISM`, `PWD`. The values of the variables taken out, 8 bytes or longer, are blanked from
the output, longest first, and so is the password of any `scheme://user:password@host` address wherever it is written: a `DATABASE_URL`
stays in the environment, only its password is not recorded. The command line itself is stored and shown as given: put
no secret in it. A check that exits 0 closes the task and is kept in `closed.check` (`run`, `source`, `commit`, `at`,
`exit`, `duration_ms`, `output`: the last 40 lines, 300 characters each, 8 KiB in all, printable text); a failing or timed-out one closes nothing, exits 4, prints the same tail, and tells the
dispatcher nothing: the worker sees it in its own turn. `--force`, for the owner and the dispatcher only, closes anyway
without running it and records `closed.unchecked` (`by`, `run`); `task ls --all` and `task show` mark such a task. A task
with no check closes as it always did.

A check that could not run is not a failed check. When the shell could not run the command (exit status 126, found but not
executable, or 127, not found), when the shell did not start at all, or when the command exits with the check's
`env_fault_rc` (an exit status from 3 to 255 in the crew's `done_check` or the task's own check, for a check that exits it
when a tool or service it needs is missing; 0 is not a choice, and 1 and 2, which a failed test run, compiler or make exit, are
refused, in the crew file and in `--check-env-rc` alike), the check could not
run (a broken environment, or a file it runs missing or not executable in the worktree), and the work was not judged: `task done` exits 6 (not 4), says so with the end of the output, and the task stays open
with no `closed.check` and no failed check on record. The run is kept on the open task as `check_env` (`kind: environment`,
`run`, `commit`, `at`, `exit`, `error`, and the same bounded `output`), `task show` says it, and the event log has an
`environment fault` line for the check. The dispatcher is told once for each task and cause, in a note that asks for a seat the check can run on; the cause is
then marked told in `check_env_told` (the task's last 8 causes, so A, B, A is not told a third time). A note that could not
be queued is said so (`the dispatcher could not be told`), nothing is marked, and the next run tries again. The same
fault again is kept, not told again (nor by a second run at once: it folds into the note that waits); a mark is made only while that fault is the one on the task. Closing the task by any path, changing its check, or putting it away takes `check_env`
and `check_env_told` away. A timeout is an ordinary failure. A check that exits 126, 127 or
its `env_fault_rc` for a reason of its own code, not the environment, is read as the environment's: pick an `env_fault_rc`
the tests never exit with.

A check that found nothing to check is not a pass: one that exits its `nothing_rc` (3 to 255, not its `env_fault_rc`;
1, 2, 126, 127 refused), as a crew-wide gate does in a repository with no `make verify`, closes the task as a pass would,
kept as `closed.check` with `kind: nothing`; `task show` and the event log say `unchecked: <command> found nothing to
check`, never `passed`.

What it says is this and no more: zmina ran that command at that commit in that worktree and it exited 0. Not that the
work is right: the files it runs are the worker's repository's (a worker can change a Makefile), and a weak check passes.
A task closed with no check says nothing of it.

On a shared machine, `turn: true` in the crew's `done_check` has closing a task take the machine's test turn first, the
one zmina's own `make test`, `test-fast` and `verify` take (`tools/testturn`): one run at a time per
machine, any worktree, crew or user, in order of arrival. A flock on `/tmp/zmina-test-turn.<n>` (as `flock` or
`lockf` take it; the kernel drops it when its holder dies) and a queue in `/tmp/zmina-test-turn.queue`;
`ZMINA_TEST_SLOTS` (1) lets more run at once. `wait` (only with `turn`; 60m by default, 24h at most) bounds the wait:
`task done` says `waiting for the machine's test turn, N ahead` and the holder every 5 minutes, `task show` `check:
waiting … since …` (or `running since …`), `doctor` the holder and the crew's waiting
checks. The check's `timeout` starts with the turn. `ZMINA_TEST_TURN` passes the turn down, so a `make verify`
inside does not wait for itself; the lock stays with `task done` until the check ends (a killed one frees it):
nothing the check left running keeps it. A wait that runs out is no failed check: nothing ran, exit code 6, the task
stays open, kept as `check_env` (`no turn on the machine in 1h of waiting for it`) and told to the dispatcher once. Without `turn` the
check runs at once; an older zmina refuses the key. Outside a check, a waiting `make test` exits 75 after
`ZMINA_TEST_WAIT` (30m; make exits 2); with `CI` set there is no turn.

A role reads its own name from `$ZMINA_ROLE`; when it runs `zmina task …` the event log records
it as the actor.

**Milestones.** A role posts one line at each milestone of its task — a step done, a deploy, waiting on someone:
`zmina task set <id> --note "<what is done> · left: <what is left>"`. The latest note is the task's last milestone:
the ui page shows it as the work's «now» line, and `task show` keeps every one in the log. Waiting on someone
else: `task set <id> waiting --on <who>`.

### Work under a lead

A role with `lead:` (a worker; its copies too) takes work only through its lead. Its tasks are filed
by the lead (a copy of it, or the lead on another node of the crew asking over the mesh) or by the owner (his hand, the
cockpit): `task new`, `task new --route`, `later take`, `task set --role` and a task asked from another node, by the
dispatcher or any other role, are refused with `researcher works under research-lead, and dispatcher is not its lead: only
research-lead (or the owner) files its tasks: zmina send research-lead "<the work>"`. The routes never pick a worker for anyone
but its lead and the owner (his hand, the cockpit; a review not even for him) (pool, continuation, review, verify say `researcher works under research-lead: only research-lead gives it work`
among the alternatives). The lead's `task new researcher` lands on a free copy as any role with `instances:` does, and queues
at the least loaded when all are busy (the lead reads it in the answer; the dispatcher is not told). Whoever filed the work
closes it: the worker's own `task done` and `task drop` (any copy of it, `--force` too) are refused with `T-1 is
research-lead's to close (researcher works under research-lead): save your result, zmina task result T-1 --file <file>;
research-lead accepts it with task done or sends it back`; the filer closes it with `task done` (once it was handed out too,
from any session: its close is no late report), or sends it back with `task set T-1 open --note "…"`; the owner's hand and
cockpit may close it too, and work the owner filed is the lead's (any copy) to close as well. Anyone else, the dispatcher,
another role and another copy of the lead included, is refused, `--force` too: `T-1 is research-lead's to close (researcher
works under research-lead), and dispatcher is not who filed it: only research-lead or the owner closes it: zmina send
research-lead "<what you want of T-1>"`. Moving a task between a worker's copies is not filing. Work zmina makes itself for a worker (the task of a failed check
after merge, a scout's news whose `task:` names a worker) is filed for its lead instead, its text ending `(This is work for
researcher, which works under you: hand it on with zmina task new researcher, or do it yourself.)`. Only for a lead placed on
the node that found the work: one placed elsewhere gets no such task (it would be made on this node, which does not run
the lead), and the dispatcher is told instead (`T-1: the check after merge failed (…), and no task was made for it: …`; a scout's `no task
made`). What the dispatcher
hears of an ordinary role's tasks goes to the lead for a worker, as a line on the lead's queue, `[zmina] researcher#2: T-1
result ready (worker-reported): … (zmina task result T-1 --revision …)` (one it acks): the result (a lead's full queue holds
only its own results back, for a later beat; the rest go on, and the dispatcher is told once per result, `research-lead's
queue did not take the line of T-1's result (…): it waits`); a closure by any role but the
lead (one the lead made is told to no one); the beat's health notes of the worker (busy too long, ended, dies on boot, not
started). A lead on another node: see A lead on another node. The
review loop makes no review of a worker's task (auto_review stamps none): the lead is its reviewer. A crew file without
`lead:` files, closes, routes and tells as before; no task file or `state.json` field is added.

### A lead on another node

A worker the crew file places on another node than its lead works under it as one placed beside it. The lead files its task
as any task for a role on another node (`task new researcher`, or `researcher@beta`; see Tasks asked from another node): it is
made on the worker's node, `by: research-lead@alpha`, and its result and closure come back to the lead as that task's outcomes
(`beta T-1 result ready: …`, `beta T-1 done: …`). The lead closes it from its own node by naming it there: `zmina task done
beta/T-1 [--note …]`, `task drop beta/T-1`, `task set beta/T-1 open --note "…"` (sent back). Only the note goes with it
(`--result`, `--force`, `--title`, another state and the rest are refused here: they are the task node's); `zmina task
show beta/T-1` reads it there as `task show beta/<crew> T-1` does (this crew's key); it goes from a role
placed here, as itself (the owner closes it on the worker's node). It is a signed close (`task-close`), queued and handed over
as a line is (`queued <id>: a close for T-1 on beta`, then `handed over to beta: …`); `zmina lines receipts show <id>` says `taken
there` or `refused: <why>`. The worker's node takes it only for a task of a role with `lead:` whose `by` is the writer (compared
whole: another copy of the lead did not file it): `T-1 on beta was filed by research-lead@alpha: only who filed a worker's task closes or reopens it from another
node, and dev@alpha did not`; a task of a role with no lead is closed on its own node. It is applied there as the lead's own
close would be (closed by `research-lead@alpha`; refused with why when the ledger refuses it: a dirty worktree, criteria with
no result). A close as done of a task with a check (its own, or the crew's `done_check` for a worktree) is taken and waits on
it: the ticker of the worker's node runs it on its next beat as `task done` would, with no lock held, then closes the task as
the lead, with the check in its closure; a check that fails or cannot run, or a task that changed while it ran, is refused
then (one that cannot run is the environment's too, as for `task done` there: kept on the task as `check_env`, the dispatcher
of the worker's node told once for the task and cause). A close that waits is bound to the task as it was when taken: a later change of its state (a drop, a reopen, back to
open too), its role or its hand-out on the worker's node supersedes it, and the beat refuses it before its check runs and
again before it closes the task (`refused: … the task became open here at …, after this close was taken (it was open then)
…`); a note, a new check or criteria, a commit does not: the beat runs the check the task has then. Each close is taken once, by its request, kept in the task (`far_closes`): a copy of it taken again (a lost receipt, a
crash) changes nothing and comes to what it came to the first time; one written before a later close of the same writer was
taken, or before the task's state last changed there, is late: `refused: … the task became open here at …, after it: nothing
changed; look at the task again`. A refusal comes back to its writer as a line: `your close <id> of T-1 on beta was refused
there, nothing changed: …`.

A worker's `todo add` whose lead runs on another node is kept on the worker's node, `to: <lead>`, and the lead is sent it as a
line that goes with the next sync: `from researcher@beta: asks you beta/A-3 «<title>»: «<the question>» · options: «…» | «…» ·
recommended: «…», because «<reason>»: answer it with zmina todo yes|done|answer beta/A-3, or lift it to the owner with zmina
todo lift beta/A-3 (it is kept there; this line is all of it that reaches you).` (the title only when it has one, options and
reason when given): the line carries the question whole, each part bounded as a line quotes it and cut shorter while the line
would not fit what the lead's node takes, since `zmina show beta/A-3`
reads nothing of another node (it says so). The lead answers it by that
name, `todo yes|done|answer|ignore beta/A-3` or `todo lift beta/A-3`: a signed `ask-reply`, its receipts as a close's. The
worker's node takes it only for an open ask addressed to the writer's role: closed by `role research-lead@alpha`; a lift puts
it on the owner's list of that node. A copy of a reply taken already is taken again with nothing done; another reply of the
same lead to the closed ask is refused as it stands (`refused: A-3 on beta is answered already, by your earlier reply «…»: this
one changed nothing`), and a lift of one on the owner's list says so (`… is on the owner's list already (lifted, or asked of
him): nothing changed`). The worker's line of the answer is kept in the ask's file with its close and queued
whether the worker is up or not (it reads it when it is next up); a full queue leaves it owed, and each beat tries again until
it is queued, once. `--from`, `--by` and `--rec-sum` are refused with
a far id, and so is `todo park`. A line that cannot be queued leaves the question on the owner's list there; `--security` is
the owner's at once, the lead sent a line of it.

Not carried across: the worker's health notes (busy too long, ended, dies on boot, not started) go to the dispatcher of the
worker's node, as before. A crew file without `lead:`, or with every lead beside its workers, works as before; `<node>/T-n` and
`<node>/A-n` are refused in a crew file that declares no `nodes:`, and for a node it does not list.

### Files written whole

Every file zmina keeps (tasks, asks, the parked list, alarms, lessons, `state.json`, handoffs, results and
checkpoints, inbox lines, messages, chat attachments, the crew file, saved screens, the ticker's launchd or systemd
files) is written whole: a hidden `.<name>.<random>.tmp` beside it, synced, then renamed over it, then the directory
synced. A reader sees the old file or the new one, never an empty or half-written one; a writer killed half way
leaves the old file and at most a stray `.tmp`, which nothing reads. A new record takes its name with a hard link,
so only when the name is free; a file system without hard links gets an error, not a name shown before its content.
A directory made for a kept file is synced into its parent, up to the one that was there. A kept file that is a
symbolic link is written through (the link stays); a link that leads nowhere is an error. `state.json.prev` is the
state before the save: a hard link to it (to a link's target), or a synced copy when that is on another file
system; a save that cannot keep it fails before it replaces anything. Not this path: the
append-only logs (`events.jsonl`, `reads.jsonl`, the ticker's log), the read meter's rate cache, and lesson drafts,
which edit files in a repository checkout.

`zmina task land` prints `T-4 landed: next 1234567 (was 89abcde)`. It writes the landing to the task as `landing: {into, commit, prev}` before the branch moves (a write
that fails refuses, nothing moved) and clears it once `landed` records it. When the record fails after the move, the
same land run again from the same HEAD records it (`T-4 landed: …, recorded on a retry`), only while the branch is at
that landing's commit. Once the branch went on (another task landed on top), zmina never records it and never writes
over it: every land of that task is refused, nothing changed, and the landing holds each batch of the branch whose
base..head holds its commit (`landings`, owner): the batch's lander answers that item by hand. A landing whose commit
the branch does not hold never moved it: the task's next land writes over it, and puts it back when its own move fails with the branch where it was read.
Run again once recorded, into any branch, it is refused, nothing changed (`T-4 not landed: it landed already (…)`): the batch's
lander answers by hand, more work lands as a new task. Another task or another commit onto a branch already at HEAD is refused.
`zmina task set --role` of a done task with a recorded landing is refused, nothing changed: a batch reads its role as its author.

