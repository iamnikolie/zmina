# Seat isolation before more autonomy

zmina's loops now merge, review and file lessons with less of the owner watching each step. Less oversight needs
harder walls: today a seat is held to its worktree by its instructions only. This note says what a dev seat can reach
on macOS today, which boundaries are cheap enough to try first, what each costs, and in what order to add them. Every
"measured" below was run on macOS with Claude Code 2.1.339, today's state in `bypassPermissions` mode (the mode zmina
seats run in), stage 1 in `dontAsk` mode with the owner's own settings loaded; `contrib/seat-reach.sh` is the probe,
`contrib/seat-isolation.settings.json` the stage 1 settings.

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

**2. Claude Code's own sandbox for Bash, plus `dontAsk` mode and an allow list for the file tools.** Claude Code runs
each Bash command under Seatbelt (macOS) or bubblewrap (Linux) when `sandbox.enabled` is set; zmina already hands each
seat its own `--settings`, so it can carry the block. This is stage 1: `contrib/seat-isolation.settings.json`.

Stage 1 shuts the file tools (Read, Edit, Write), and only them:

| What, for the file tools | Today | Stage 1 |
|---|---|---|
| ssh keys, mesh keys, cloud and forge tokens | read | shut (deny rules) |
| everything outside the worktree and temp: other worktrees (their `.claude/` and `.mcp.json` too), `~/.zmina`, programs on PATH and the zmina binary they link to, the Claude namespace, shell rc files, the rest of `~` | write | shut (not on the allow list; `dontAsk` refuses) |
| the worktree's own `.git`, `.claude/`, `.mcp.json` | write | shut (deny rules) |
| the worktree | write | write |
| temp | write | write, shared by every seat |

Every row holds only for a seat started in its task's worktree. `./` in the allow list and the Bash sandbox's own
write grant are the dir the session starts in, and zmina starts a seat in its role's `dir` today: the projects tree
for the dev and reviewer seats, a main checkout for some. Started there, `Edit(./**)` and Bash write every checkout
under it, the programs `~/.local/bin` links into them (the zmina binary among them) included: a Write into a sibling
checkout succeeded on a fixture. Stage 1 is therefore a seat started in the worktree, one per task (below).

The file tools were measured with a Write to fixtures: a 0755 script outside the worktree, a file in `~/.zmina` and
in another worktree were refused ("Permission to use Write has been denied because Claude Code is running in don't
ask mode"), `.claude/` and `.mcp.json` in the worktree too ("File is in a directory that is denied"; a `.git` dir's
hooks are also refused by Claude Code's own protection, the `Edit(./.git)` rule covers the worktree's `.git` file), a
file in the worktree was written, and `git commit` in it worked.

**What stage 1 does not shut: Bash.** The Bash sandbox refuses many direct reads and writes (measured with the probe
from a session started in the worktree: the key files cannot be listed, the ssh agent, tmux sockets and the Chrome CDP
port are refused, a write under `~` outside the allowed dirs fails, the network is held to the listed hosts). None of
that is shut, because Bash still writes places whose content runs as the owner, outside any sandbox, and through
them reaches the rest. The first three rows Bash writes directly; the last two it reaches through what it planted:

| What Bash still reaches in stage 1 | Measured | What it opens |
|---|---|---|
| another worktree's `.claude/settings.json` and `.mcp.json` (under `~/.zmina/worktrees`) | written (review, fixture: `printf` into both files of a sibling worktree succeeded; a control write outside the allowed dirs was refused in the same session, so the sandbox was on) | a hook or MCP server that runs as the owner, unsandboxed, when that worktree's next seat starts: its author on a reject, its reviewer. Kit seats load project settings (`--setting-sources project,local`), and stage 1 starts each seat in its worktree |
| `~/.zmina`: `state.json`, inboxes, tasks, the mesh outbox, other worktrees, the top-level scripts, other crews' dirs | written (the sandbox's `allowWrite`; a `denyWrite` of the worktrees dir also shut the seat's own, measured) | forged lines to any seat (the channel tags), rewritten tasks, and code the owner or a ticker runs; `denyWrite` names only the code dirs it knows |
| `~/.cache` (the sandbox's `allowWrite`): `remote-verify`'s cached public-check program, its pass records and its run worktrees; other tools may cache code there too | in the grant; not probed (read from the settings and the scripts, no write into the real cache) | a program the owner runs: `remote-verify` runs `~/.cache/remote-verify/publiccheck-<key>` whenever it is executable, and the key is a hash of what the seat can compute (two git object ids and the Go version). A forged done check: `remote-verify` exits 0 without running when a pass record for the commit is there, and its name and first line are computable too. Owner git commands in the run worktrees, whose `.git` file a seat can point at a git dir of its own (hooks, `core.fsmonitor`). Moving the done check to the ticker (stage 1 below) does not help while this cache stays writable by the seat |
| programs on PATH (`~/.local/bin`, `~/go/bin`, Homebrew) and the zmina binary `~/.local/bin` links to | refused to Bash directly from the worktree; one step away through the planted hook. A Write overwrote a 0755 script outside the worktree and it kept its mode (review, fixture, `bypassPermissions`): an overwritten program stays runnable | code run as the owner by whoever calls it next: the ticker, the merge loop, every seat, the owner |
| the owner's home: keys, shell rc files, `~/.gitconfig`, `~/Library/LaunchAgents`, the Claude namespace, the main checkout's `.git/hooks` and `.git/config` | refused to Bash directly; one step away through the planted hook | the planted hook has the owner's whole reach, keys and network included |

Also open: moving a ref in the main checkout (a worktree reaches its git dir); file-tool and Bash writes in temp,
which every seat shares; an MCP tool or other tool the allow list names.

Only an OS boundary around the whole seat shuts these: a `sandbox-exec` profile (option 3) or a Unix user per seat
(option 4), with stage 2's courier taking `~/.zmina` off the seat's write list. Narrowing stage 1 further (a
`denyWrite` over other worktrees' `.claude/` and `.mcp.json`, or starting isolated seats without project settings)
would close the one path the last review measured, not the class: `~/.zmina` holds more code the owner runs, and a
deny list is never complete. Stage 1 is not a safe seat and this note does not offer it as one: it shuts the file
tools and makes the casual Bash path fail; a seat that means to get out still does, one seat start later.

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
- The Bash sandbox does not cover the Read and Edit tools. In `bypassPermissions` they write wherever no deny rule
  names the place: Write overwrote a 0755 script outside the worktree and it kept its mode, so any program on PATH
  (the zmina binary through `~/.local/bin`) could become the seat's code, run as the owner by whoever calls it next.
  A deny list is never complete, so stage 1 leaves `bypassPermissions`: `permissions.defaultMode: dontAsk` with an
  allow list of `Read`, `Edit(./**)` and temp. Every other write is refused without a dialog, so the seat never
  stalls on one. The `--settings` mode wins over the namespace's `bypassPermissions` (measured with it loaded), as
  long as zmina passes no `--permission-mode` to the seat. The deny rules then only need the worktree's own
  `.git`, `.claude/` and `.mcp.json`, whose hooks run as the owner at the next start, and the key reads.
- An `Edit(...)` deny rule enters the Bash sandbox as well: `Edit(//**/.git/**)` refused git's `index.lock` and
  broke every commit. Places outside the worktree are left to `dontAsk`, not to deny rules.
- The probe never opens a program for writing: on macOS an open for write, even one that writes nothing, makes the
  kernel kill the program's next start (SIGKILL) until the file is copied to a new inode.

Friction, in order of cost: `~/.zmina/bin/remote-verify` and the crew's done-check reach the test server over ssh, so
a sandboxed seat cannot run them (stage 1 below gives them another way); `zmina ls`, `peek` and anything else that
asks tmux sees no panes; every tool beyond Read, Edit in the worktree and sandboxed Bash (WebFetch, WebSearch, MCP
tools, skills) is refused until the allow list names it, which also shuts WebFetch as a way out the Bash sandbox does
not see; a task that edits a repository's own `.claude/` files (skills, commands) cannot do it with the file tools; a
package host off the list fails a build until it is added; `~/.cache` and temp are the only writable places outside
the worktree and `~/.zmina` (Go's build cache under `~/Library/Caches` needs adding on a seat that builds).

**3. A Seatbelt profile around the whole seat** (`sandbox-exec -f seat.sb claude ...`). It covers what option 2
does not: the file tools, MCP servers, hooks, every child. Measured: a `sandbox-exec` inside another starts, so
Claude Code's own Bash sandbox can still run inside it. Costs: the profile must let Claude Code reach the Keychain
(its login), its namespace (sessions, history) and the API, and zmina's hooks write `~/.zmina` from inside the seat,
so the write side cannot be narrowed before stage 2. `sandbox-exec` is marked deprecated, but Seatbelt under it is
what Chrome, Codex and Claude Code itself use. A denial shows only in
`log stream --predicate 'sender == "Sandbox"'`: debugging is the main cost. Middle friction. It and option 4 are the
only boundaries here that shut what stage 1 leaves open: a hook a seat plants starts inside the next seat's wall too.
Whether a profile can deny other worktrees while it allows the seat's own is not measured.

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
`contrib/seat-isolation.settings.json` to the seat's `--settings`, with the paths filled in for that crew (its zmina
home) and no `--permission-mode` of its own, so the seat runs in `dontAsk`. The kit rule keeps `sandbox` zmina's, so a
kit cannot loosen it. The done-check and `remote-verify` move out of the seat: the seat asks (`zmina task done`
already runs the check; it would run it from the ticker's process instead of the seat's shell). That does not stop a
seat from forging the check's result while the check's cache in `~/.cache` stays on its write list. `zmina doctor` says
which seats are isolated and runs the probe in one of them. An isolated seat is started in the task's worktree,
fresh for each task, never in the role's `dir`. Stage 1 is not a security boundary (see "What stage 1 does not shut"):
no seat gets more autonomy or less oversight because it runs isolated. A trial on a reviewer seat, started per review
in the worktree it reviews, shows the friction; it proves nothing about containment.

**Stage 2, zmina's state behind the courier.** Open the courier socket on macOS too (`LOCAL_PEERPID` names the
caller there as `SO_PEERCRED` does on Linux), route a seat's `send`, `ack`, `todo add`, `task result` and `task done`
through it, and take `~/.zmina` off the seat's write list, keeping only its own worktree. Move the channel tags out
of the plain `state.json` into a file the seat cannot read. After this a seat cannot forge a line, rewrite another
task or reach another worktree.

**Stage 3, whole-process walls.** A Seatbelt profile (option 3) or a Unix user (option 4) on macOS; the namespaces
of the courier-socket design on Linux. The first stage after which a seat can be called contained, and the one any
loss of oversight waits for. Codex seats move to `workspace-write` with the worktree as `dir` at the latest here.

Moving a ref in the main checkout stays open until a seat works in its own clone instead of a worktree of the main
one; the merge loop's check of what it merges is the guard for a moved ref only. Hooks and config of that git dir
are shut in stage 1 for the file tools; Bash is refused them directly and reaches them through a planted hook, like
the rest of the owner's home.
