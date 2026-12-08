# Seat isolation before more autonomy

zmina's loops now merge, review and file lessons with less of the owner watching each step. Less oversight needs
harder walls: today a seat is held to its worktree by its instructions only. This note says what a dev seat can
reach on macOS today, which boundaries are cheap enough to try first, what each costs, and in what order to add
them. Every "measured" below was run on macOS with Claude Code 2.1.339 in `bypassPermissions` mode, the mode zmina
seats run in; `contrib/seat-reach.sh` is the probe, `contrib/seat-isolation.settings.json` the stage 1 settings.

## What a dev seat reaches today

A seat is a Claude Code (or Codex) process of the owner's Unix user, started by the ticker in a tmux pane, its
working directory the task's worktree. Nothing below the instructions keeps it there. Measured with
`sh contrib/seat-reach.sh` from a seat's Bash tool:

| What | Reach | Why it matters |
|---|---|---|
| `~/.ssh/id_*` | read | every host the owner's keys open, the test server included |
| ssh agent (`SSH_AUTH_SOCK`) | holds keys | signs as the owner without reading a key file |
| `~/.zmina/mesh/*.key` | read | the owner key signs organizations, node keys sign envelopes |
| `~/.zmina/mesh/peers.json`, `revoked.json` | write | which nodes this one trusts |
| gh, gcloud, kube, docker, Codex `auth.json` | read | cloud and forge tokens |
| `~/.zmina/state.json` | read, write | every seat's channel tag: a seat can forge a zmina line to any other |
| `~/.zmina/crew.yaml`, `crew.d/`, `bin/`, `hooks/` | write | code and rules the ticker and every other seat run |
| the Claude namespace (settings, hooks, agents, plugins) | write | a hook written there runs in every seat, the dispatcher's too |
| other worktrees, `~`, the repos | write | another task's branch, the owner's files |
| the main checkout's `.git/refs/heads` | write | a worktree shares its git dir: a seat can move `main` |
| the main checkout's `.git/hooks`, `.git/config`; `.claude/`, `.mcp.json` of a checkout | write | code that runs as the owner, outside any seat, at the next git command or seat start |
| shell rc files, `~/.gitconfig`, `~/Library/LaunchAgents` | write | the same, at the owner's next shell, git command or login |
| tmux servers of the user | connect | `send-keys` into the dispatcher's pane |
| the owner's Chrome | MCP tools, CDP on localhost | the owner's logged-in sessions |
| the network | any host | exfiltration |
| the login Keychain | not probed | Claude Code keeps its own login there; a read can raise a dialog |

Codex seats: `~/.codex/config.toml` says `sandbox_mode = "danger-full-access"` and `approval_policy = "never"`, and
their `dir` is the whole projects tree: the same reach as a Claude seat.

## Boundaries, cheapest first

**1. Deny lists in Claude Code settings alone** (`permissions.deny`, `Read(~/.ssh/**)`, `Edit(...)`). Measured: they
hold in `bypassPermissions` for the Read and Edit/Write tools ("File is in a directory that is denied by your
permission settings"). They do not touch Bash: `cat ~/.ssh/id_ed25519` reads it. A deny list is also only a list:
Edit outside the worktree stays open wherever no rule names the place. Alone it closes the casual path, nothing
more. Friction: none.

**2. Claude Code's own sandbox for Bash, plus deny lists for the file tools.** Claude Code runs each Bash command
under Seatbelt (macOS) or bubblewrap (Linux) when `sandbox.enabled` is set; zmina already hands each seat its own
`--settings`, so it can carry the block. Measured with `contrib/seat-isolation.settings.json`:

| What | Today | Stage 1 |
|---|---|---|
| ssh keys, mesh keys, cloud and forge tokens | read | shut (the files cannot even be listed) |
| ssh agent | open | shut |
| tmux servers | open | shut (unix sockets refused) |
| `~/.zmina/bin`, `hooks/`, `crew.yaml`, the mesh trust files, the Claude namespace | write | shut (see the namespace below) |
| the main checkout's `.git/hooks` and `.git/config`, `.claude/` and `.mcp.json` of any checkout | write | shut |
| shell rc files, `~/.gitconfig`, `~/Library/LaunchAgents` | write | shut |
| `~` and the rest outside the worktree, but for temp, `~/.cache` and `~/.zmina` | write | shut |
| network | any host | only the listed hosts |
| the Chrome CDP port on localhost | open | shut |
| `~/.zmina` (state, inbox, other worktrees) | read, write | read, write: the zmina CLI needs it |
| the main checkout's `.git/refs/heads` | write | write: Claude Code lets a worktree reach its git dir |

Every "shut" write row holds for both sides: Bash (the probe run by the seat's Bash tool) and the file tools (a Write to each
place, refused with "File is in a directory that is denied by your permission settings"; measured in a scratch
repository with a worktree, and with a scratch file under `~` for the `~/` rules).

Traps found while measuring, each now in the file:

- `network.strictAllowlist: true` is needed. Without it, in `bypassPermissions`, a host not on `allowedDomains` is
  let through (`http://example.com` answered 200).
- `excludedCommands` does not take a command out of the sandbox while `allowUnsandboxedCommands` is `false`
  (measured: an excluded command still could not list `~/.ssh`). Without `allowUnsandboxedCommands: false` the model
  may ask for an unsandboxed run, which `bypassPermissions` approves without asking (not measured; the setting is
  there to rule it out).
- A `Read(...)` deny rule also enters the Bash sandbox's read deny list. Denying `~/.zmina/state.json` breaks every
  zmina command in the seat (each warns it cannot open the state and goes on without it: `zmina ls` saw no ticker
  beat), so stage 1 cannot hide the channel tags.
- The Bash sandbox does not cover the Read and Edit tools: without the deny rules, Read printed a file on the
  sandbox's deny list and Write created one outside every allowed path. Bash cannot write the shared git dir's
  hooks and config or a checkout's `.claude/` settings (Claude Code protects them itself), but Write can unless a
  rule names them, and each of those runs code as the owner outside the seat later. The file therefore denies
  `//**/.git/**`, `//**/.claude/**` and `//**/.mcp.json` for the file tools (commits go through Bash, which needs
  none of them), and the owner's shell rc files, git config and LaunchAgents by name.
- The rules for `.claude/` cover the default namespace `~/.claude`. A crew whose `CLAUDE_CONFIG_DIR` is elsewhere
  must add that path to the Edit rules: the file as it stands keeps it from Bash only (the write list), not from
  Write. Stage 1 fills in the crew's namespace.

What it does not stop: Edit outside the worktree where no rule names the place (a deny list is never complete:
any file some other program later runs or trusts is a way out until a rule names it); MCP tools (the Chrome
extension among them: drop them from the seat with `drop_tools`); writes in `~/.zmina` (another seat's inbox, tasks,
other worktrees, the mesh outbox); moving a ref in the main checkout; the channel tags in `state.json`.

Friction, in order of cost: `~/.zmina/bin/remote-verify` and the crew's done-check reach the test server over ssh,
so a sandboxed seat cannot run them (stage 1 below gives them another way); `zmina ls`, `peek` and anything else that
asks tmux sees no panes; a task that edits a repository's own `.claude/` files (skills, commands) cannot do it
with the file tools; a package host off the list fails a build until it is added; `~/.cache` and temp are the
only writable places outside the worktree and `~/.zmina` (Go's build cache under `~/Library/Caches` needs adding on
a seat that builds).

**3. A Seatbelt profile around the whole seat** (`sandbox-exec -f seat.sb claude ...`). It covers what option 2
does not: the file tools, MCP servers, hooks, every child. Measured: a `sandbox-exec` inside another starts, so
Claude Code's own Bash sandbox can still run inside it. Costs: the profile must let Claude Code reach the Keychain
(its login), its namespace (sessions, history) and the API, and zmina's hooks write `~/.zmina` from inside the seat,
so the write side cannot be narrowed before stage 2. `sandbox-exec` is marked deprecated, but Seatbelt under it is
what Chrome, Codex and Claude Code itself use. A denial shows only in
`log stream --predicate 'sender == "Sandbox"'`: debugging is the main cost. Middle friction; worth it for the read
side (keys) once option 2 is in.

**4. A Unix user per seat.** The one boundary that also holds the Keychain, ptrace and signals, and does not depend
on a profile being complete. Costs: a Claude login per user (`claude setup-token` into its environment), a sudoers
line so the ticker can start a seat as that user (the owner's decision), group-shared git with
`core.sharedRepository=group`, a tmux server per seat that zmina's own user can still drive, and `~/.zmina` writes
only through the courier socket (stage 2). High friction; right for seats that read untrusted text, as the earlier
courier-socket design already said for Linux.

**5. Codex's sandbox.** `sandbox: workspace-write` per role (the key exists) writes only in the working directory and
its writable roots, with the network off, but reads the whole disk: keys stay readable. Its `dir` has to become the
task's worktree, not the projects tree. A seat on the shared app server cannot be sandboxed apart from the others
(the earlier design's rule stands). Low friction for the write side; the read side needs option 3 or 4.

## Staged plan

**Stage 0, no code.** Run `contrib/seat-reach.sh` in one seat of each kind and keep the output as the baseline.
Drop the Chrome, Drive and Docs MCP tools from dev and reviewer seats (`drop_tools`, as the dispatcher already has).
Give the test server's check its own ssh key with a forced command (`command="..."` in `authorized_keys` of the test
user only), so a key a seat holds runs the check and nothing else.

**Stage 1, one zmina change, off by default.** A role key (`isolate: true`) makes zmina add the settings of
`contrib/seat-isolation.settings.json` to the seat's `--settings`, with the paths filled in for that crew: its
namespace, its zmina home, the task repo's git dir. The kit rule keeps `sandbox` zmina's, so a kit cannot loosen it.
The done-check and `remote-verify` move out of the seat: the seat asks (`zmina task done` already runs the check;
it would run it from the ticker's process instead of the seat's shell). `zmina doctor` says which seats are
isolated and runs the probe in one of them. Try it on a reviewer seat first: a reviewer reads, writes little and
runs no build.

**Stage 2, zmina's state behind the courier.** Open the courier socket on macOS too (`LOCAL_PEERPID` names the
caller there as `SO_PEERCRED` does on Linux), route a seat's `send`, `ack`, `todo add`, `task result` and `task done`
through it, and take `~/.zmina` off the seat's write list, keeping only its own worktree. Move the channel tags out
of the plain `state.json` into a file the seat cannot read. After this a seat cannot forge a line, rewrite another
task or reach another worktree.

**Stage 3, whole-process walls for the seats that read untrusted input.** A Seatbelt profile (option 3) or a Unix
user (option 4) on macOS; the namespaces of the courier-socket design on Linux. Codex seats move to
`workspace-write` with the worktree as `dir` at the latest here.

Moving a ref in the main checkout stays open until a seat works in its own clone instead of a worktree of the main
one; the merge loop's check of what it merges is the guard for a moved ref only. Hooks and config of that git dir
are shut in stage 1 for both Bash and the file tools.
