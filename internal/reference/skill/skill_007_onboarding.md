## Onboarding

`zmina demo` runs offline with a temporary crew and a new local repository. A scripted developer changes a
sample page. A scripted reviewer checks the proposed commit against the request. The work waits while its
branch is unmerged. After a real two-parent merge into local main, the delivery check records the exact
revision, review and a quiet receipt. The command checks the merged content and prints its SHA-256 digest.
It uses system Git at `/usr/bin/git` with no hooks, global config, remotes or network transports. It never
starts a model, touches the selected crew or installs anything.

- `zmina demo --keep` ends with a `cd` into the kept crew and the commands to look inside, ready to paste.
- `zmina demo --keep --json` retains a successful run and prints machine-readable proof. Both flags are
  optional. In the retained directory run `git -C crew/work show main:index.html` to see the date and
  `git -C crew/work rev-parse main^1 main^2` to compare both parents to the printed base and head.
  Use `zmina --crew ./crew/crew.yaml work show W-1` for the closed work. Delete the retained directory
  when finished. Without `--keep`, the temporary directory is removed.
- `zmina template list` shows software, research and publishing examples. Add `--json` for assignments
  and success criteria. `zmina template new software ./sample --name sample` creates an editable standby
  crew in a new directory. Its parent must already exist. Existing destinations are refused, including
  empty directories and symlinks. Omitting `--name` gives the crew and session prefix a random suffix.
- In the new directory, edit `crew.yaml` and `agents/*/AGENT.md`, add approved inputs to `work/` and check
  `zmina --crew ./crew.yaml work ls --all`. Review the empty, separate namespace and any runtime settings
  before starting a role. The dispatcher is kept while running. The other roles are manual. Generation
  starts no processes, copies no credentials and schedules no ticker. Update the absolute namespace if you
  move the folder. Commit `crew.yaml`, `agents` and `README.md` before `zmina up`, and keep `namespace/` out of git.
- `zmina init` writes `~/.zmina/crew.yaml` and prints the two commands that put it into git: `zmina up` refuses a crew
  file that is not committed.
