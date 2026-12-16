## Loop — merge

`loop: {repo: <path>}` in the crew file has the ticker take an accepted task of that repository into local main, with no model:
gated, merged, recorded. Off unless the file says so (`loop: off` is the same). `repo` is required (a path; `~` and a path
relative to the crew's dir are taken). It installs nothing: what it merged is installed by hand (`make install` in the
checkout, which also installs the machine's test turn as `zmina-testturn` for scripts outside the repository), when the owner says so. `install` may be written only as `off`; any other value is refused when the file is read, and
so is any other key. Every zmina that works the crew's directory must be this build before it is set: an older one warns of the
unknown key and runs no loop, and drops `loop` from a task file it rewrites (a merged head is in main all the same, so nothing is
merged twice). It never pushes, tags or releases, and never touches a seat's session. It runs on every node that runs the crew.

Why install stays by hand: a loop that installs must keep the build it replaces able to roll back to, watched by something that
is not the new build, alone over a binary every crew of the machine shares, and on the exact source it gated; the three paths
the reviews found still open there (a checkout that moves during make install, two crews claiming one binary at once, resident
jobs that cannot be listed for certain) are parked, not shipped.

- **What it takes.** A task of the repository that is `done`, has a worktree, and whose last review (the highest round, Review)
  accepted exactly the worktree's current head; the head is not in main already, and the loop has not taken that head. Only
  what a review accepted after the loop's first pass (`since` in `loop.json`): work accepted before is the owner's to merge. One
  at a time, in the order the tasks were closed: while one is in hand (merging, a failed gate being sent back, held for the
  owner), nothing more is merged. A ledger with a task file that does not read gives nothing (a review that did not load may be
  the one that rejects): the pass gates and merges nothing and says once in the ticker's log `loop: nothing taken: the ledger
  does not all read: task T-3.json`; a merge in hand waits for a pass that reads it whole.
- **The journal.** `loop.json` is the loop's journal: the task in hand, its phase (`failing`, `merging`, `held`) and each step
  done of it (the failed gate recorded, the task sent back). A step that changes anything outside it is written there first, so a
  pass that died half way (a signal, a crash, a ledger that could not be written) is finished by the next one from the step it
  reached. A merge already in main is only recorded on the task. Only a missing journal starts a fresh cutoff.
  An unreadable, malformed or incomplete journal or an unknown phase pauses the loop. The ticker and `zmina doctor`
  report the problem. Keep the damaged file, compare the ledger with local main and restore a verified journal
  before resuming. Deleting the journal loses the cutoff and can leave an outstanding merge unrecorded.
- **The beat.** The ticker's step reads the ledger and `loop.json` and spawns `zmina _loop` on its own (output to the ticker's
  log) only when there is something to look at; a pass holds `loop.lock`, so one runs at a time, and the beat is never held up by
  a make verify.
- **The gate.** The checkout of the repository must be on `main` and clean (`git status --porcelain` empty), else the loop waits
  and says why once (`loop-waits`). The merge is built in the repository's gate worktree, on local main: `git merge --no-ff -m
  "Merge <the task's title>" <head>`, then `make verify` there (30m at most), the whole of it in the machine's test turn (the one
  `make test` and `make verify` take, `tools/testturn`, in order of arrival; shown to a run that waits as `make verify (merge
  gate)`; up to 1h of waiting; a turn not got in that time is a gate the machine could not run, below), so lint and vet queue
  as the tests do. The gate worktree is one directory for each repository, `<the repository's name>-<8 hex of the hash of its
  path>` in the user's cache dir (`zmina/gate/` under `os.UserCacheDir`: `~/Library/Caches` on macOS, `~/.cache` or
  `$XDG_CACHE_HOME` on Linux), kept between runs, so that Go's build and test cache, keyed by the package directory, stays warm;
  not in the temp dir, which macOS clears of what was not touched for about 3 days, so a gate after an idle weekend would build
  cold. With no user cache dir (or none that can be made) the worktree is `zmina-gate/<name>` in the machine's temp dir, as it
  was before; a worktree an earlier zmina left there is never listed by `zmina work ownerless` either. Each run holds
  `<dir>.lock` and resets the worktree first (a merge left undone aborted, main checked out, every untracked and ignored file
  taken away, then checked to be clean and at main), and makes it again when it is not a worktree of the repository or does not
  reset. A gate that finds the lock held (another gate of the repository, a rule's) builds in a new temporary worktree in the
  temp dir instead and takes it away after; two gates never share a directory. The check's `TMPDIR` is the machine's temp dir
  and the worktree's path is a resolved one, both with their links resolved (macOS's `/var` is `/private/var`, and git gives
  paths resolved): a test that compares the two passes in the gate as it does in a check run elsewhere. The gate's worktree is
  no work of a crew: `zmina work ownerless` does not list it. A conflict or a red gate merges nothing: the task is reopened
  for its author with why (`The merge loop did not merge it: …`, the files that conflict or the last line of make verify's output)
  and, for a red gate, under `What failed:` the lines of its whole output that say what (each `--- FAIL` with what the test
  printed, under it or with `-v` before it, a `panic:` and what follows, a package's `FAIL` line, a package that did not build; with none of them, the
  last 10 lines), about 4 KiB at most; the loop's own events and the owner's check keep the one line. A red make verify is run
  once more on the same merge before it judges: green the second time, it is a flake, not the task's: the task is merged, and one
  task to fix the tests that failed (`Flaky in the merge gate: TestA, TestB`, urgent, for the role that did the work, through its
  lead) is filed once main has it, unless a task of that title is still open (`loop-flaky`). The merge of a head whose tree is
  the one the crew's own done check passed on when the task was closed (the author merged main in, and main has not moved) is
  not run again: that tree was checked.
- **Main red alone.** A gate that stays red on a main the loop does not know green (one it did not move to after a green gate,
  nor check alone), or red on the same tests as the last red gate of another task, has main checked alone. Main green: it is
  known so, and the red is the task's. Main red: the red is not the task's, and nothing is sent back: one urgent task to mend
  main is filed (`Main fails make verify on this machine: …`, reused while open), and until main moves the loop gates only that
  task and says once what it waits for (`loop-main-red`; `loop-main-moved` when main moved, by the fix or by hand).
- **Conflicts ahead.** Each time the loop moved main, every task of the repository still out (open, waiting, or done and not in
  main) whose branch no longer merges with the new main (`git merge-tree`) is told now, once per main, with the files, so its
  author merges main in while the change is fresh, not when its turn at the gate comes (`loop-conflict-ahead`). The task is then
  handed out, as a reject in review is (`loop-gate`; background work: it waits on pace while that waits, Limits: Class). The second failure of the task in a row reopens nothing: a check on the
  owner's list, and the loop takes nothing more until he closed it (`loop-held`, then `loop-released`). A gate the machine could
  not run (make not found, no turn in an hour) judges nothing and is run again.
- **The merge.** A green gate moves main, decided holding the state's lock (every change of the ledger takes it): the task still
  `done`, its last review still accepting the head its worktree is still at, the loop still on and the crew not stopped, the
  checkout on main, clean and where the gate found it. Then `git merge --ff-only <merge>` in the checkout, and the task records
  the head, the gate, the merge and when (`loop` in its JSON) in the same hold (`loop-merged`), and where its work reached main
  (`reached`, `by merge`, recorded by `loop`; see Where the work reached main). That is the end of it: nothing is
  in hand, and the next task may go. Anything of that changed meanwhile: nothing is merged (`loop-not-merged`, with why); what is
  still accepted is gated again.
- **Where it shows.** `task show T-4`: `loop: merged 9f8e7d6c5b into main (27 Nov 14:00, make verify green); install by hand`,
  or `loop: gate conflict at 1a2b3c4d5e (27 Nov 14:00): the merge with main conflicts in …`. The events `loop-merged`,
  `loop-not-merged`, `loop-gate`, `loop-reopened`, `loop-waits`, `loop-held`, `loop-released`, `loop-flaky`, `loop-main-red`,
  `loop-main-moved` and `loop-conflict-ahead` are in `zmina log`.

