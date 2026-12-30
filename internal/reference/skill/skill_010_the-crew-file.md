## The crew file

`~/.zmina/crew.yaml`; another crew is its name first or `--config <name>` (`~/.zmina/<name>/crew.yaml`; such a
crew is named `<name>` unless it says otherwise, so it gets its own tmux
server, ticker and session prefix), or any file with `--crew` / `$ZMINA_CREW`. A crew file that is not there is
refused naming the crews that are: `crew: … does not exist; the crews here: ops (--config ops)`. Relative paths in
the file are relative to the file, except a role's `dir:`, which is relative to the crew's resolved `dir:`
(after this node's overrides). An absolute or `~/` role dir keeps its own location; an absent role dir inherits
the crew's dir. Keys zmina does not know are warnings with their line (a typo
shows), not errors; a top-level key of your own is named `x-<name>` (notes, anchors for `<<`): never read, never warned of. `zmina init` writes a starter with
every role that has `<agents>/<role>/AGENT.md` (`--agents`, default `agents/` next to the crew
file), and says what to set next: `notify:` (or `plugins:`), so what waits on the owner reaches him, and `later_sweep:`,
so parked items get a verdict (both are in the starter as comments). Change it with `zmina seat` (below), not by hand. A full example crew with boot documents
is in the repository's `examples/`.

```yaml
namespace: ~/.claude                     # CLAUDE_CONFIG_DIR of Claude roles (default ~/.claude; init writes yours)
owner: [alex, alex.k]                    # the names the owner goes by in --on: a task waiting on one of them is on his todo
dir: ~/work                              # default working directory (default ~)
# claude: /opt/bin/claude                # the claude binary (default: claude from PATH)
agents: ~/.zmina/agents                  # <role>/AGENT.md boot documents (default: agents/ next to this file)
dispatcher: dispatcher                   # this role is always kept up
stuck_minutes: 90                        # busy longer -> the dispatcher hears of it
recover_stalls: false                    # opt in to a guarded nudge and checkpoint resume
idle_minutes: 30                         # idle longer with no active task -> the dispatcher hears of it
idle_task_minutes: 15                    # idle longer holding an open task -> the dispatcher hears of it
release_idle_minutes: 30                 # a keep: manual role idle longer is released: tasks to later, down (default off)
boot_grace: 2m                           # how long a started role may boot: its lines go when its boot turn ends, at most this long after
remote_control: true                     # open roles to Remote Control (per role too); default true
read_guard: true                         # big cat/sed/Read become zmina read (per role too; Claude roles); default false
delivery: native                         # how lines reach roles: native (default: the agent's own channel) | tmux (per role too)
delivery_mid_turn: true                  # the dispatcher's acked lines may go into a turn it is in (default true; false: at its end)
renotify: 30m                            # an unacked line is said again this often (default 30m; off)
info_lines: true                         # lines that ask nothing of the dispatcher go as FYI, no id, no ack (default true)
doorbell: true                           # a big delivery to a role goes as one short doorbell line and the text waits in the inbox (default true; off: every line whole)
crossing: true                           # a line that crossed a newer line of its reader's on the same task is delivered behind a [written …] mark (default true; off: lines as written, no word of --task at boot)
decide: on                               # every role takes its own recommendation, carries on, and records it with `todo decided` for your review; only what is critical waits on you (default off; see Todo)
morning: 08:00                           # when (in timezone:) the dispatcher hears yesterday's cost in one line (default 08:00; off)
drop_env: [MY_TERMINAL_*]                # variables kept from the roles, on top of the built-in list
drop_tools: [Artifact, Workflow]         # Claude Code tools every role starts without (--disallowedTools)
skills:                                  # the skill list Claude roles are sent with every request, trimmed (default: Claude Code's own)
  listing: 9k                            # the most characters the list takes; descriptions are shortened to fit (1k-1000k)
  desc_max: 250                          # each description cut at this many characters (Claude Code's default 1536)
  off: [anthropic-skills:docx]           # skills left out; exact names as the list shows them, no patterns
  name_only: [kreida]                    # skills listed by name, without a description
  user_only: [harvest]                   # hidden from the model; /harvest still runs it
kit_from: [library, namespace]           # the folders a role's kit is taken from, in order, the first that holds a name winning; namespace: the namespace's skills/ and agents/ (see Kits)
kit_base: {hooks: [recall]}              # entries every role with a kit gets before its own (default none)
output_cap:                              # what one tool result puts into a Claude role's context (default: Claude Code's own)
  bash: 12k                              # characters of a Bash output given inline (4k-128k; Claude Code's default 30k)
  read_tokens: 6k                        # tokens one Read returns (1k-200k)
  mcp_tokens: 8k                         # tokens one MCP tool result takes (1k-200k)
context_max: 400k                        # every role's, unless it sets its own (default: none)
context_action: compact                  # every role's, unless it sets its own (default compact)
restart_at: 250k                         # a role holding a task this full restarts fresh from its note (default 250k; off)
restart_idle: 1h                         # ... and one idle this long over 100k (default 1h, 20m at least; off)
restart_done: 150k                       # a role whose task is done, holding none, this full restarts fresh (default 150k; off)
start_max: 40k                           # a fresh Claude session's first request this full -> one item on the owner's todo (default 40k, 10k at least; off)
memory: {every: 7d, max: 3k}             # zmina's memory pass: a model tidies the roles' auto memory past max, at most every (default on; off)
notify: [push-cli, send, --title, zmina] # a push to you goes through this (text last; a string: sh -c, $1; a leading ~/ in a list is your home); off: none wanted, doctor stops warning
notify_on: [reminder, blocking, version] # what is pushed: reminder, blocking (holds a role up), ask (every new ask), version; default reminder, blocking, version
quiet_hours: 23:00-08:00                 # in timezone:; blocking and ask pushes wait until it is over (default none)
notify_again: 24h                        # an item that still blocks is pushed again this often (default 24h, 1h at least; off)
ask_shelf: 7d                            # a look left unanswered this long lapses: a decision takes its recommendation, a check is set aside (default 7d, 1h at least; off)
ask_budget: 8                            # asks to you per role in 7 days (default off)
owner_lang: ru                           # the language you read: every role writes its questions to you in it (default: none said)
plugins:                                 # programs told of what reaches you, able to answer back: a phone bridge (name; on, quiet_when_active, timeout, dialog_after, run, actions optional; see Plugins)
  - {name: pager, on: [ask, blocking, dialog, answered], quiet_when_active: 5m}
timezone: Europe/Warsaw                  # the clock reminder times, role schedules, the budget's day and usage's days are read on (default: this machine's)
lessons: on                              # daily triage of the roles' lessons into one draft MR on the crew's agentic-os (default off; see Lessons); {prune: on} adds the weekly pass that offers rules to take out (default off)
learn: on                                # zmina counts its own shifts: hard signals a day, every crew of this user on this node, no model (default off; see Learn)
worktree_gc: daily                       # the ticker runs `task gc` once a day: closed tasks' merged, clean worktrees go (default off)
cleanup: {after: 7d, leftovers: {db: {list: ..., name: "db-t{task}", remove: ...}}, daily: [...]}  # once a day: what a task closed that long ago left on this machine goes, by its name; the daily commands run (default off; see Cleanup)
dispatch: {orders: [{id: calls, when: {watch: calls}, do: {task: sales, title: "Summary of {subject}"}}], notes: [...]}  # the built-in dispatcher's rules: standing orders code applies before any run, notes its model reads, the ladder's limits (default none; runtime: pass only; see The dispatcher pass)
later_sweep: {role: dispatcher, every: 7d, older: 14d, max: 12}  # the ticker hands that role the stale parked items as one task, each to get a verdict (role is required, never a runtime: pass one; the rest are the defaults; default off; every zmina must be this build first; see Later)
checker: verifier                        # the role that compares what waits on the owner with its source: a decided item it found to hold (todo checked) leaves his list, he sees the ones found wrong (default none; a role of this crew; see Todo, The crew's checker; every zmina on the crew's files must be this build first: an older one warns of the unknown key and lists them all)
done_check: make test                    # closing a task with a worktree as done runs this there and needs exit 0 (or {run, timeout: 10m, commit: true, env_fault_rc: 3, nothing_rc: 78, turn: true, wait: 60m}; off or none: no check, the default; see What checked means)
auto_review: on                          # a done task with a worktree is reviewed by the seat the review route picks; a reject reopens it, up to 2 rounds ({rounds: 1-5}); needs a review route; default off; every zmina must be this build first; {verify: on}: a 2nd seat checks a reject's findings; {plant: 10}: 1 round-1 review in 10 reads a planted copy; {sample: 4}: a trusted role gets 1 round, 1 in 4 a deep check (all off by default); see Review
loop: {repo: ~/src/acme}  # the merge loop: a task of that repository whose last review accepted its head is merged into local main once make verify passes on the merge; it installs nothing; repo is required, install may only be written as off; off or absent: none; every zmina must be this build before it is set (an older one warns of the unknown key and runs no loop); see Loop
rules: {accept: shadow}                  # which kinds of typed question a rule decides for you, each off, shadow or on (kinds: accept, crew-sync, seat, priority; default off); seat may be a block, {mode: shadow, max: 3}, max being rules.seat.max, the most instances the seat rule may bring a role to (1 to 9; unset, the rule never says yes); criteria: {card: shadow} names the kinds read by meaning, each criteria:<kind> (a draft accepted by your criteria); pings: 2 is how many samples of accepted drafts a day reach you at once (0 to 50; absent 0: every sample waits for your digest); a kind, a mode or a key it does not know fails the load; your key: set it with zmina rules set (your shell only); a restore of the file that changes it is refused to a role; on acts only when your hand last set it (accept, crew-sync, seat, criteria:<kind>; priority reads as shadow), seat's max and pings too (else seat reads as shadow, pings as 0) (Rules; drafts: Rules, A kind read by meaning; Todo, The seat rule; priority: Rules, The priority rule; doctor: a rules line); every zmina must be this build before it is set
rank: 1                                  # your order of your crews for the next seat start while memory is short: the lower starts first (a whole number from 1; anything else fails the load; absent: no rank); your key, by hand in each crew file: zmina seat set refuses it to everyone, and a restore of the file that changes it is refused to a role; with `rules: {priority: …}` the priority rule ranks the start after a memory shortage by it, in shadow only in this build (Rules, The priority rule; doctor: a rank line); every zmina must be this build first (an older one warns of the key)
reconcile: on                            # a seat that holds an open task should be up: a task or a line for a seat that is down starts it (assign), the beat starts one found down with an open task (restart; tries: 1-5 failed starts before it is marked broken) and reports, with orphans: down also takes down, a session no role names (orphans: down|report|off); or a block naming only the parts it wants: {assign: true}; default off; every zmina must be this build first; see Reconcile
courier: off                             # no courier service beside the ticker: a line for a role waits for the beat, up to a minute (on or off; default on; see The ticker)
retention: 45d                           # how long finished work stays where it is before the ticker's daily pass moves it to archive/ (30d at least, or off; default 30d; see Retention)
work_idle_after: 2h                      # how long an open work may sit with no step at work, no part open and nothing waited on before the dispatcher hears of it, and how long its own wait may hold one with every step done, once for each such stretch (a span, or off; default 2h; see Works)
limits:                                  # how the crew spends its plans; pinned and stop in % of the 7-day (Claude) and weekly (Codex) window; antigravity: agy pools; see Limits
  claude: {pinned: 80, stop: 99, warn: 75, checkpoint: 90, hold: 97}   # from pinned only work that needs Claude goes to it, from stop nothing (defaults 80 and 99); warn, checkpoint: % of every window the plan reports, tell the dispatcher / ask for checkpoints; hold: deliver nothing until the reset, a number for the short window, off, or {five_hour: 97, seven_day: off} (defaults 75, 90, 97 on the 5-hour window only)
  codex: {pinned: 80, warn: 75, checkpoint: 90}                        # from pinned only work that needs Codex goes to it (default 80); the same warn and checkpoint for its weekly window; hold: {week: 97} to hold it (Codex has no short window, so by default nothing is held)
  # pace: on (default) or off: background work (scheduled, --loop, scouts) waits while the long window runs ahead of pace
routes:                                  # the dispatcher's routing rules in order, the first that matches and yields a seat wins; see Routes
  - other_crew: {repo_under: ~/work/acme-lg, tell: box/acme}   # a repo under it is another crew's: tell its dispatcher
  - continuation: {fresh_over: 80}       # --after T-n: the seat that did it, a fresh copy once its context is over 80%
  - project: {api: dev-api}              # a project's owner seat
  - kind: {design: designer}             # a kind of work's seat
  - review: {first: designer, again: [dev-api]}   # --kind review --of T-n: never the author, nor its model family ({same_family: on}: a separate seat of it may)
  - pool: {seats: [dev-api, scribe], by: limits}  # the rest: a free seat of the emptier plan
busy: copy-or-pool                       # a busy seat gives way to its copy, or a free seat of its plan (pool: no copies); default copy-or-pool
route_override: optional                 # required: a seat picked by hand against the routes has to say why (default optional)
day_start: "09:00"                       # when morning, tomorrow, thu or a date rings (default 09:00)
planner:                                 # the values the built-in planner works by (a role with builtin: planner); each optional
  slice: one behaviour, an hour's work   # how big one task may be, free text (default: about an hour of one seat's work, one behaviour, useful merged alone)
  specs: specs                           # where it writes specs; relative: in the crew file's directory (default <crew dir>/specs)
  answer_by: "18:00"                     # local time HH:MM (8:05 too, kept as written) by which the owner answers its questions (default 18:00); not a time of day: a load error
                                         # a planner: block with no builtin: planner role loads with a warning (doctor: warn crew)
# x-defaults: &d {model: opus}           # a key of your own: x- and a name; zmina never reads or warns of it; an anchor here merges into a role with <<: *d
# call: acme                             # a name for the main crew on this node, in place of default; it moves no tmux server, ticker or session name; one word; on a named crew a warning, ignored
# name: ops                              # a second crew: tmux -L zmina-ops, its own ticker
# prefix: ops-                           # default session names (default zm-, a named crew's <name>-); no '/': it reads as <node>/<crew>
# retired: "2026-11-05"                  # zmina crew retire writes these two: this crew is no longer the live one
# moved_to: box-ops/ops                  # ... and went on as this crew; alone it marks the crew retired too
# spare: true                            # the owner's standby copy: no ticker by design; the cockpit never shows it red
# org: acme                              # the organization this crew is a member of: opens only with the owner's signed declaration listing it (see Organization)
# home: alpha                            # a crew over more than one node (see Placement): the node that runs the roles with no place, and a dispatcher; required once nodes: is set
# nodes:                                 # the machines it runs on, each with the keys it sets for itself (claude, notify, lessons ...: anything else under a node is a load error on that node); one file, the same on every node
#   alpha: {}
#   beta: {claude: /opt/bin/claude}       # a prefix here renames every session of that node: Placement says when it is safe
# projects:                              # the ui page's colour per task project (default: one of five, by name)
#   site: {tint: p3}                     # p1 … p5: pin one when two projects collide
roles:
  designer:
    keep: manual                         # manual | always
  dev-api:
    session: zm-dev-api                  # default <prefix><role>; other sessions message it by this
    dir: ~/work/api
    boot: read AGENTS.md, then wait for a task   # default: read <agents>/<role>/AGENT.md and boot
    about: the api service, backend      # the dispatcher routes by this line
    model: opus                          # --model
    args: [--chrome]                     # extra claude flags
    drop_tools: [Agent]                  # this role also starts without these
    keep_tools: [Workflow]               # ... and keeps these of the crew's list
    skills: {desc_max: 500, off: []}     # its own, field by field over the crew's; a list it sets replaces the crew's
    output_cap: {bash: 40k, read_tokens: 'off'}  # its own, field by field; off: Claude Code's own for that one
    kit: {skills: [review], agents: [scout], rules: [house], mcp: [tracker]}  # the skills, subagents, rules, hooks, MCP servers and settings it gets, by name (see Kits; default: none)
    resume: always                       # start on the role's last conversation (claude --resume)
    expires: 2026-11-01                  # a seat with an end: past it, reported for removal once down (a temporary role, zmina seat add --temp, is removed by itself)
    context_max: 200k                    # conversation fuller than this -> trimmed once idle (150k, 1m; 50k at least; off)
    context_action: clear                # compact (default: /compact) | clear (/clear, then the boot line again)
    release_idle_minutes: 120            # its own (minutes; off: never released)
    restart_at: 300k                     # its own (off: never restarted for its context); restart_idle, restart_done too
    batch: 5m                            # routine lines go together, one turn a window (1m to 1h; default off; The batch window)
    budget: 20                           # API-equivalent $ a day it (its copies with it) may spend (default none)
    instances: 6                         # a set of instances, it and dev#2 … dev#6 (1 to 9, keep: manual): a fresh one per task (Routes)
    lead: research-lead                  # the role it works under: another role, not the dispatcher, with no lead of its own (one level); its copies too; zmina ls and the ui list it under its lead; only the lead (or the owner) files and closes its tasks (Tasks: Work under a lead)
    place: beta                          # with nodes:, the node that runs it (default home), or a list ([alpha, beta]): each runs its copy; every other node keeps it in the file and never starts it
    # roam: true                         # with a place of two nodes or more: one agent held by one node at a time, that hops (Roaming)
    # twin: true                         # with a place of two nodes or more: a copy on each, one agent, each told what the others did (Twins)
    # folder: notes                      # with a place of two nodes or more, in an organization: this folder under its dir is one over the nodes, kept through the shared space (Seat folder)
    # folder_skip: ["data/**"]           # globs relative to the folder its sync leaves out, kept on each node as they are
    # folder_max: 200M                   # what the folder's shelf in the space may take (default 200M, never past the space's budget)
    was: [dev-beta]                      # its old names (Old names): what was kept under one is the role's, a line or task to one reaches it
  scribe:
    schedule: "0 19 * * 1-5"             # cron: minute hour day-of-month month day-of-week, on timezone: (default: this machine's)
    prompt: write today's summary        # one line typed at each run
    pace: off                            # its runs (and its task new --loop) go ahead of the weekly pace: urgent work (default on: they wait; see Limits)
    fresh_each_run: true                 # a run finds it plainly idle at or over restart_done (any size if off): restarted fresh first, no note
  planner:
    builtin: planner                     # runs a role text zmina ships first (planner, dev, reviewer); another value is a load error and fails doctor
                                         # three ways: built-in alone (builtin:, no boot: and no AGENT.md), mixed (builtin: and a boot: or AGENT.md of its own), its own alone (no builtin:)
                                         # the start line: "run zmina skill planner and work by the text it prints; this crew's values: slice: …; specs: <absolute dir>; answer_by: …"
                                         # (dev, reviewer: "run zmina skill dev and work by the rules it prints"); mixed adds "; then, this crew's own instructions, which win where they differ: <its boot>"
```

**Recommended context sizes**: `context_max: 250k`, `restart_at: 180k`, `restart_done: 60k`. Every turn of a Claude role
reads its whole conversation again, so the mean context of a turn is most of what the role costs. `context_max` compacts
an idle role sooner, `restart_at` restarts a role holding a task from its checkpoint note before its conversation
grows large, and `restart_done` restarts a role fresh once its task closed: set low, a session per task. These are
advice, not defaults. The defaults are unchanged (`context_max` none, `restart_at` 250k, `restart_done` 150k) and no
running crew changes unless its file does. `zmina doctor` reports each crew-level value past them in a `context` line
that names the key to set, and lists in one line the roles whose own value is past them; a role the owner talks to
directly may keep a higher value, and nothing silences that line. A Claude role's conversation past `restart_at` (200k at
the least) that nothing is about to shorten — it holds no task to be restarted for, or that restart was given up (no note
came), and `context_max` is off or its trim left it over the limit (a `context_max` that is on compacts it when it gets
there) — is hygiene, not a question for the owner: nothing goes on his todo or to the plugins. The dispatcher gets one health note a conversation (event `long-talk`; `long_talk` in the role's state), which starts `<role>: long conversation, <size>, ` — the line its standing order keys on: a role nobody talks to it has save `zmina task checkpoint` and restarts with `zmina restart <role> --fresh`; a role the owner talks to it leaves to him, and the role's status says it to him: `219k long` in `zmina ls` (`long` in `--json`), `long conversation 219k` on its cockpit card. One that shrank and grows long again is told again. A long-conversation check an earlier build put on the owner's todo is closed on the beat (done, `long conversations go to the dispatcher now, not to the owner; zmina moved it`, event `long-talk-closed`). Codex roles are not measured, since the sizes
come from Claude crews, and the dispatcher only by `context_max`: it is never restarted for its context.

**Fresh start size** (`start_max`, default 40k, 10k at least, `off`): every turn of a role reads its whole
conversation again, the part it started with too: the instructions (CLAUDE.md files and the auto memory index
`MEMORY.md`, loaded whole), the skill list, what session-start hooks add, the tool, agent and MCP lists, the role's boot
and Claude Code's own prompt and tools. That start is paid on every turn of every role, and once more on every
restart. On each beat the ticker reads the first reply of each up role's conversation (a Claude transcript's head:
input, cache read and cache write of that request). While any is over `start_max` there is one item on the owner's
todo, a look (nothing to answer; event `start-size`): `fresh sessions start at 54k tokens, start_max 40k`, the roles
over it with their sizes and the largest parts of the heaviest start. zmina closes it once every start it measures is
under the limit (event `start-size-closed`) and opens it again the next time one is over. An item the owner closed, or
that lapsed, is not opened again until a start is a tenth heavier than it said. `zmina doctor` (`start`) measures the
newest conversation of each Claude role of the last 7 days and says what takes each large part down. The parts are
estimated from their characters (about 2.6 a token); what they leave of the measured size is Claude Code's own.
A Codex role is measured from its thread's rollout under its CODEX_HOME; its parts (Codex's instructions, skill list,
AGENTS.md, tool definitions, boot) are scaled to the measured size.
`zmina init` writes the three values into the starter it creates, never into a crew file that exists.

### The crew file lives in git

**A crew starts only from a crew file committed in git as it is.** The file a crew loads is a file of a git clone:
`~/.zmina/<crew>/crew.yaml` is a link to it (the state, the history and every other file of the crew stay in `~/.zmina/<crew>/`),
or the file itself lies in a clone. What the clone holds is what the crew runs: there is no copy to fall behind.

- **No start from a file that is not committed.** Every start of every kind (`up`, the ticker's reconcile, a schedule, an alarm,
  a task's seat, a restart) is refused while the file is in no git repository, untracked, ignored, or has a change not committed
  (staged or not): `dev: not started: the crew file (crew/crew.yaml in ~/office) has changes not committed, and a crew starts only
  from a committed file: commit them, or git checkout them away`. A restart is refused before it ends the session. The ticker counts
  no failed try for it (no seat is marked broken), starts each seat once the file is committed, and tells the dispatcher once.
  Sessions that are up stay up. A git that cannot be asked (no git, a timeout) counts against: it fails closed.
- **A change is a commit.** `zmina seat …`, `zmina crew retire` and `zmina crew history --restore` write through the link and commit
  the crew file alone in its clone (`crew: dev: model` / `by zmina seat set (hand)`); whatever else is staged there stays staged.
  A `zmina seat …` edit then pushes it at once (below); `crew retire` and `crew history --restore` leave it to the ticker's next
  try. A commit that fails (a hook, an ignored path) leaves the change written and says so: nothing starts until it is
  committed. An edit by hand in the clone is the crew's at once and stops every start until committed.
- **Applying a change from elsewhere is `git pull` in the clone, by a hand, except where it loses nothing.** The ticker fetches the
  clone's remote every 15 minutes (`--no-tags`, batch ssh, 30 s at most) to count what it is behind. When the clone is behind its
  remote branch, its whole working tree is clean (no changed, staged or new file), it holds no commit of its own, and git is in the
  middle of nothing (no merge, rebase, cherry-pick, revert, bisect), zmina runs `git merge --ff-only --no-overwrite-ignore` there itself and logs it
  (event `source-ff`: `the clone ~/office was 2 commits behind origin/main with nothing changed in it: zmina fast-forwarded it`);
  nothing goes to the owner or the dispatcher then. It never pushes, resets or stashes, and never touches a tree with a change in it
  or an ignored file of the clone's own that the remote branch starts to track.
- **zmina pushes the crew's clones itself.** Every clone the crew's settings come from (the crew file's, and those of `agents:` and
  `kit_from:`) is pushed by zmina: at once by the `zmina seat …` command that committed in it (`zmina: pushed 1 commit to
  origin/main; the other nodes of the crew take it by themselves within a few minutes`), and by the ticker, at most every 2 minutes,
  while it holds commits its remote branch has not: every commit of the branch, the crew file's and the work beside it. A clone also
  behind has its commits put on top of the remote's first (`git rebase`), only when its tracked files hold no change, git is in the
  middle of nothing and no commit of its own is a merge; a rebase that stops is undone whole (`… a hand merges them`). The same edit
  made on two nodes (a move writes it on both) leaves the second level with the remote and nothing to push. It never forces, never
  pushes another branch, and leaves a branch that follows no remote alone. A refusal or a network that did not answer is said by the
  command and tried again by the ticker.
- **Work left uncommitted is committed.** When every change in such a clone (changed, new and deleted files git does not ignore) has
  lain untouched for an hour, the ticker commits them all as one commit, `chore: work left uncommitted on <node>, committed by zmina`,
  listing the files, and pushes it with the rest; one file changed lately makes it wait. It never commits a file named like a file of
  secrets (`.env`, `*.pem`, `*.key`, `id_rsa`, `*credentials*.json`), one whose content looks like a key or a token, or one over
  1 MB: those stay, said once in the ticker's lines (`left uncommitted: docs/keys.md looks like it holds a key or a token: a hand
  looks at it`), until a hand commits, ignores or removes them.
- **A peer's other file is fetched at once.** A node that hears from another node of the crew (the hello of the mesh, every minute
  while they talk) that it holds a crew file with another hash fetches its clone then, not at the next quarter hour, and again every
  2 minutes while the peer tells that same hash, for 30 minutes after it was first heard (its commit may be pushed later than the file
  changed, and pushing changes no hash); past that the quarter-hour fetch is left to find it, and a new hash starts it again. The next
  beat fast-forwards a clean clone as above. So an edit made and pushed on one node is on the others within
  a minute or two of their next contact.
- **A commit can ask a node to start a role's copy.** `zmina seat place add <role> <node> --up` writes the trailer
  `Zmina-Up: <role>@<node>` into its commit. The node it names, once it has the commit (its own fast-forward or a hand's pull), starts
  its copy if it is down and the file places it there, with a first line from zmina: it is the new copy on this node, its folders here
  start empty, and it asks the copy on the other node for a handover (`zmina send <role>@<other> "handover please …; answer with
  zmina send <role>@<this node>"`), which answers it by the same road. A line from a role's own copy on another node starts the
  copy it is for when that one is down (events `copy-woke`, `copy-wake-failed`), so the handover never waits for a hand. Only commits of the crew file taken since the last beat are read
  (the first beat of a new build only notes where the clone is), each ask once, none older than 3 days; a start that fails is said once
  (`crew file: analyst was asked to start here (commit 1a2b3c4d) and did not: …`). Event `placed-up`.
- **The source is watched.** Each beat reads the file's state in its clone (two `git` calls, no network) and the folders the roles'
  settings come from (`agents:`, each folder of `kit_from:`). What it finds goes to the owner's todo, not the dispatcher's model:
  - **The owner's todo, once.** A clone behind its remote that zmina could not move (a change in its tree, commits of its own, git
    half way through something), a clone on no branch or one that follows none, a folder of settings in no repository or with files
    not committed: each is **one open item** from zmina (`zmina todo`: role `zmina`, by `zmina housekeeping`) that says what is so and
    carries the command that fixes it (`To fix it, run: git -C ~/office pull --ff-only`). One item holds a condition: while it lasts,
    the item's words are updated (the count of commits grows) and no second one is made, one the owner closes is not made again, and
    zmina closes it itself when the condition clears (`zmina closed it`; event `housekeeping-closed`). If it comes back it is a new
    item. A git that could not be asked or that timed out closes and opens nothing, and a clone is called behind on the todo only when
    zmina refused to move it for a reason that lasts. Several crews of a machine whose crew files lie in one clone make one item
    between them, from the crew that took it first; a settings folder is a crew's own, or shared by the crews that use it. Events:
    `housekeeping` (an item made).
  - **The dispatcher keeps two lines**, event `source`, once for each change: why no role starts (the file is not committed), and a
    clone with commits that stayed unpushed 10 minutes, while the ticker could not push them itself (`crew file: the clone ~/office has 4 commits not pushed to origin/main: other nodes do not have
    them`, source `zmina`: the words a crew's `dispatch:` order matches with `when: {from: zmina, has: "not pushed to origin"}`).
  A trouble gone is forgotten, and told again if it comes back. `zmina ls` prints the same as `source:` lines while there is any;
  `zmina doctor` has a `source` line (`fail` when nothing starts, `warn` for the rest). The folders only warn: they never stop a start.
  The other self-checks of zmina's go the same way (Todo, zmina's own items).
- **Across nodes the file goes by git.** Each node's `~/.zmina/<crew>/crew.yaml` links into its own clone of the same repository
  (cloned at the same path, as the file's paths are the same on every node). `zmina crew push` is refused for a crew whose file is in
  git: zmina pushes the commit itself and the other nodes take it by themselves (above); a hand's `git push` and `git pull` are left
  for what zmina refused. `zmina crew pull <node> --diff` still compares the two.

| Command | Does |
|---|---|
| `zmina crew source [--fetch] [--json]` | how the crew file stands: its clone, path, branch, commit and state, whether the crew starts, and each drift. `--fetch` fetches the remote first. |
| `zmina crew source <path in a clone> [--use-clone]` | by the owner's hand (a role is refused): move the crew file there and link it. With no file there, the file's bytes go there as they are and are committed (not pushed); a file already there must be the same bytes, or the difference is shown (`-` there, `+` here) and nothing changes: two files are made one by the owner. `--use-clone` says the clone's file is the crew's next one: it must be committed there as it is, the difference is shown (`-` the crew's, `+` the clone's), and the crew's file stays a version of `zmina crew history` (how `zmina crew source --use-clone`), so a restore brings it back. The link replaces the file in one rename and the crew is loaded through it; one that would not load gets its file back. Run again, it says the link is in place. A crew file that is a link elsewhere is refused. |

### Kits — what a role gets by name

A role's `kit` names what it gets, kind by kind: `skills`, `agents` (subagents), `rules`, `hooks`, `mcp` (MCP servers)
and `settings`. Each name is looked up in the folders of `kit_from`, in order, and the first folder that holds it gives
it; `kit_base` lists entries every role with a kit gets, before its own (a role without `kit:` gets none of them). In a
folder each kind has its place:

| Kind | In a folder |
|---|---|
| `skills` | `skills/<name>/SKILL.md` (the skill is the folder) |
| `agents` | `agents/<name>.md`; a Codex role's: `agents/<name>.toml`, a Codex agent file |
| `rules` | `rules/<name>.md` |
| `hooks` | `hooks/<name>.json` |
| `mcp` | `mcp/<name>.json` |
| `settings` | `settings/<name>.json` |

A relative folder is relative to the crew file; one in `kits/` next to it, where zmina builds the roles' kits, is
refused. The word `namespace` is the crew's namespace (`CLAUDE_CONFIG_DIR`): only its `skills/` and `agents/` are looked
up there, read as files, so a skill already rendered for the namespace is reused without a copy. A name is a plain word
(a letter or digit, then letters, digits, `.`, `_`, `-`; no path), listed once in its kind.

What the file states wrongly is a load error: a role with `kit` and no `kit_from`, a name that is not plain or is listed
twice, an empty or twice-listed folder, a folder in `kits/`. An unknown kind under `kit:` is a warning with its line, as
any unknown key. A name no folder holds does not stop the crew (one stale entry never stops the ticker); `zmina doctor`
fails it in a `kit` line naming the role, the kind and the name (`role alex: kit skills review: in no folder of
kit_from`), and the crew check of an edit (`zmina seat`) refuses the file. A name more than one folder holds is a `kit`
warning that says which folder gives it; a folder of `kit_from` that is not there is a warning too. A role placed on
another node (Placement) has its kit resolved there, never here. A crew with no `kit_from`, `kit_base` or `kit` reads,
checks and starts exactly as before. A zmina older than kits cannot refuse what it does not know: it warns of the
unknown keys and starts those roles on the namespace's whole set. So every node that runs the crew is on a kit build
(doctor's `versions`) before the keys go into its file, and is never rolled back below one while they are there.

`zmina kit show <role> [--json]` lists what the role's kit resolves to, kind by kind, with the folder each entry comes
from (and the later folders that hold it too), the dir zmina builds it in (`<crew dir>/kits/<role>/`) and the flags a
Claude role's start carries with it: `--setting-sources project,local --plugin-dir <kit> --append-system-prompt-file
<kit>/rules.md --strict-mcp-config` (and `--mcp-config <kit>/mcp.json` with `mcp` entries), beside zmina's own
`--settings`; a Codex role's: `--kit-config <kit>/codex-config.json` to its bridge (an Antigravity role's:
`--kit-config <kit>/antigravity-config.json`), and with skills that they are linked into `.agents/skills` of the dir it
starts in. It exits 1 while its start is refused: a name in no folder, a file not well formed, or a Codex or
Antigravity kit naming a kind not applied to it yet.

A Claude role with a kit starts on it. Each start builds its dir afresh (an instance has its own, `kits/<role>#2/`): a
Claude plugin named `kit` (`.claude-plugin/plugin.json`), `skills/<name>` linking to the skill folders that won (never
copies), `agents/<name>.md` copied from the subagent files that won (Claude Code skips a plugin's subagent file that is
a link), and `rules.md`, the rules' text joined in their order and appended to the system prompt. An entry dropped from
the kit is gone at the next start; a subagent edited in its folder reaches the role at its next start. The role's skills and subagents read `kit:<name>`. Its
start passes the flags above after the role's `args`, and zmina's `--settings` always, whatever its `delivery`: with
`--setting-sources project,local` the namespace's user settings, skills, plugins, subagents, `CLAUDE.md`, hooks and MCP
servers stay out (the repo's own `CLAUDE.md`, `AGENTS.md` and project settings, Claude Code's built-ins and zmina's own
hooks and status line stay in), so a role whose `args` bypass permission prompts (`--dangerously-skip-permissions`,
`--permission-mode bypassPermissions`) gets `skipDangerousModePermissionPrompt` in zmina's `--settings`; so does any role `bypass: on` starts. The login is
the namespace's, read in place. A role with a kit whose `args` pass `--settings`, `--setting-sources`, `--plugin-dir`,
`--append-system-prompt-file`, `--strict-mcp-config` or `--mcp-config` is a load error.

Kit `hooks`, `mcp` and `settings` are applied too, each a JSON file:

| Kind | The file | In the kit |
|---|---|---|
| `hooks` | a Claude Code hooks file, `{"hooks": {"<event>": [<group>, ...]}}` (as a plugin's `hooks/hooks.json`) | `hooks/hooks.json` of the kit dir: every file's groups for an event, in the kit's order (`kit_base`'s first) |
| `mcp` | an MCP config, `{"mcpServers": {"<name>": {...}}}` | `mcp.json` of the kit dir, passed with `--mcp-config`: the only servers the role starts with |
| `settings` | a JSON object of Claude Code settings | zmina's `--settings`, under zmina's own keys |

A kit hook runs beside zmina's own hooks and the status line tap, which stay in zmina's `--settings`; in its command
`${CLAUDE_PLUGIN_ROOT}` is the role's built kit dir, so a hook names its script by an absolute path. Settings are set in
the kit's order, a key a later entry sets too being the later one's (the role's own after `kit_base`'s); a key zmina
sets itself (the crew file's settings for the role: `bashOutputMaxChars` of `output_cap`) is zmina's, and under that
cap the start leaves out the kit's `env.BASH_MAX_OUTPUT_LENGTH`, which would go around it (doctor warns). A hooks file that
names no hook (or whose event is not a list), an MCP config that names no server, two `mcp` entries naming the same
server, a settings entry that is not an object, or one that sets a key the kit rule refuses (below) refuses the start,
as a name in no folder does, rather than starting the role without it; `zmina doctor` fails it (`role alex: kit hooks
guard: <file> names no hook: ...: its start is refused`) and `kit show` says `not started` and exits 1. `zmina doctor`
warns of a key two settings entries set and of one zmina sets itself (zmina's is the one the role starts with), and
lists, in an `ok` line, the keys of the namespace's `settings.json` a kit role no longer gets:
every key its `--settings` does not set, and `hooks` always (the namespace's own hooks never run in it); the status
line counts as kept, as the tap runs it. A second `ok` line names the keys it gets with another value than the
namespace's, as the kit or zmina sets them (`role(s) alex get these keys of .../settings.json with another value, their
kit's or zmina's: effortLevel`). A role whose lines are typed (`delivery: tmux`) gets no hooks of zmina's, but
with a kit its `--settings` carries the status line tap, so the owner's own status line still draws there.

The kit rule: what a kit may set is one rule, fail closed. A kit's settings shape the model's work in its turns (which
model, how it thinks, what it is told and writes, which tools it may use) and nothing else: what runs around a turn
(hooks, the status line), what zmina reads on the screen or in the session's files, where settings, plugins and
servers come from, login and updates, and the permission mode and dialogs zmina relies on stay zmina's. Only these
keys are taken: `$schema`, `model`, `fallbackModel`, `effortLevel`, `alwaysThinkingEnabled`, `outputStyle`,
`language`, `attribution`, `includeCoAuthoredBy`, `includeGitInstructions`, `respectGitignore`, `bashOutputMaxChars`,
`autoMemoryEnabled`; `permissions` with only `allow`, `deny`, `ask` and `additionalDirectories`; `env` with only `TZ`,
`LANG`, `LANGUAGE`, `LC_*`, `BASH_DEFAULT_TIMEOUT_MS`, `BASH_MAX_TIMEOUT_MS`, `BASH_MAX_OUTPUT_LENGTH`,
`CLAUDE_CODE_MAX_OUTPUT_TOKENS`, `MAX_THINKING_TOKENS`, `MCP_TIMEOUT` and `MCP_TOOL_TIMEOUT`. Every other key is
refused, one a later Claude Code release adds among them: `disableAllHooks` (it would switch off zmina's hooks and
status line), `hooks` (a kit's hooks are its `hooks` entries, beside zmina's), `statusLine`, `enabledPlugins` (it
would load the namespace's plugins into the role: a kit names no plugin), `crossSessionInbound`,
`skipDangerousModePermissionPrompt`, `allowManagedHooksOnly`, `parentSettingsBehavior`, `cleanupPeriodDays`,
`permissions.defaultMode`, `permissions.disableBypassPermissionsMode`, `env.CLAUDE_CONFIG_DIR`, `env.PATH`,
`env.ZMINA_ROLE`, `theme` and the rest; a `permissions` or `env` that is not an object is refused whole. The crew loads
with such an entry and the role is marked, as with a name in no folder: its start is refused, `kit show` says `not
started` and exits 1, `zmina doctor` fails it naming the entry and each key (`role alex: kit settings quiet: sets
disableAllHooks, which would switch off zmina's hooks and status line: its start is refused`), and the crew check of an
edit (`zmina seat`) refuses the file. No start carries a refused key in its `--settings`: the rule is held to the
values it copies, and a settings file that no longer reads or passes there refuses the start (`its kit settings changed
since their check`), never starts it without them; the crew's other roles start as before. A Codex kit's agent file, which shapes its subagent's thread, is held to the same rule (Codex applies only
some of its keys today; the list holds whatever a release adds): only `name` (the entry's own or none: Codex names the subagent by it, so another would hide it from `kit show`,
replace a built-in such as `default` or drop a kit agent of that name), `description`, `developer_instructions`,
`nickname_candidates`, `model`, `model_reasoning_effort`, `model_reasoning_summary` and `model_verbosity`; any other key (`approval_policy`, `sandbox_mode`, `hooks` and their
trust state, `features`, `skills`, `plugins`, `mcp_servers`, `profile`, ...) refuses the start alike (`kit agents
scout: <file> sets approval_policy, which a kit's agent file may not set (...)`). A Codex kit's hooks files reach only
`hooks.<event>` of the events Codex knows, and its `settings` and `mcp` are not applied (below).

A Codex role with a kit starts on it too, on the same Codex home and login (read in place), stdio or shared alike. Each
start builds its dir afresh: `skills/<name>` linking to the skill folders that won, `agents/<name>.toml` copied from
the agent files that won, `rules.md`, and `codex-config.json`, a thread config of nested JSON objects (never dotted keys) that its bridge is passed
(`--kit-config <kit>/codex-config.json`, after `--profile`) and lays over the profile in every `thread/start` and
`thread/resume`: every skill of `<codex_home>/skills`, `~/.agents/skills` and the admin root `/etc/codex/skills` off
(`skills.config`, read afresh at each start, found and named as Codex finds and names them: every `SKILL.md` up to six folders below any of them, through
linked folders, never into a dot folder, within Codex's own bounds on the walk; a skill's name is its front matter's
`name:` read as YAML and put on one line, else its folder's, `<plugin>:<name>` below a folder with a plugin
manifest; Codex tells skills apart by their `SKILL.md`'s real path, and an entry by name switches off every skill of
that name: so a skill there that is one of the kit's, the same file, stays on, one with a kit skill's name in another
file is switched off by its `path`, and every other one by its `name`), Codex's bundled skills off
(`skills.bundled.enabled=false`), every plugin `<codex_home>/config.toml` enables off by name and the rest by
`plugins._default`, `features.apps=false` (no ChatGPT apps block, connector tools or recommended plugins), the rules
as `developer_instructions`, each subagent as `agents.<name>` (`config_file` its copy, `description` its file's), and
under `hooks` the kit's hooks and their state (below).
Over the profile, a table is merged key by key, a list is the profile's then the kit's, the kit's
`developer_instructions` follow the profile's, and the role's own `model`, `reasoning_effort`, `sandbox`,
`approval_policy` and `service_tier` still win. The `<codex_home>` is the role's (`codex_home`, else `~/.codex`), the
shared daemon's too. The global Codex `AGENTS.md` is still read. A bridge whose kit config is not there or does not read
does not start.

A Codex role's kit skills reach its thread through the dir its session starts in (its own `dir:`, or a task's
worktree): each start links `<dir>/.agents/skills/<name>` to `kits/<role>/skills/<name>`, where Codex finds a dir's own
skills. A link there whose target is under the crew's `kits/` is zmina's: one of a skill the kit no longer names goes at
the next start (`kit-skill-unlinked` in the log), one pointing elsewhere is replaced. Every other entry is never
touched: a folder, file or link of the dir's own with a kit skill's name wins over the kit's (`kit-skill-kept` in the
log, a `kit` warning in `zmina doctor` for the role's own dir). In a git checkout each link's path
(`/<path below the top>/.agents/skills/<name>`) goes first into one marked block of the repo's `info/exclude`, in its
common dir and so shared by every worktree of the repo: zmina adds a line only when the block lacks it, never removes
one (another worktree may need it) and never touches a line outside the block (each stays byte for byte; the file
keeps its mode, its CRLF lines, and, when it is a link, stays one), so `git status` of the worktree and of the main
checkout stays clean. zmina reads and writes that file under a lock of its own beside it
(`info/zmina-exclude.lock`, made once and left there), so starts at once in worktrees of one repo, by crews with state
of their own, keep each other's lines. A dir outside git gets the links without exclude lines. A dir whose `.agents` or
`.agents/skills` is a link (to a global skills folder, say) or no folder is refused its start before anything is
linked, removed or added to the exclude file, and `zmina doctor` fails the role (`role pat: <dir>/.agents/skills is a
link to <target>, not a folder: …: its start is refused`): links made through it would land outside the dir, and their
exclude lines would not match what git sees; with no kit skills it is left as it is. A link that cannot be made, or
an exclude file that cannot be written, refuses the start. Two Codex kit roles that start in one dir take each other's
links away at each start: `zmina doctor` warns of them. A Codex role without a kit (its kit dropped from the crew
file, say) only has zmina's links into its own `kits/<role>/` taken away at its start (`kit-skill-unlinked`), never
another role's in the same dir, and writes nothing else; a Claude role writes nothing in any dir or exclude file.

A Codex role's kit hooks are the same files as a Claude role's (`hooks/<name>.json`, `{"hooks": {"<event>":
[<group>, ...]}}`, Codex's hooks.json shape): each event's groups go to `hooks.<event>` of the thread config, in the
kit's order (`kit_base`'s first), after any the role's profile gives that event. Codex runs a hook of a thread's config
only once it is trusted, so zmina computes each one's hash as Codex does (sha256 of the hook's declaration as Codex
normalizes it: event, matcher where the event reads one, command, timeout with Codex's default filled in, async, and
statusMessage, onFailure, additionalContextLimit when set) and passes it as
`hooks.state."/<session-flags>/config.toml:<event>:<group>:<handler>".trusted_hash` (`session_start`, counted from 0),
with `enabled=true` beside it, so an `enabled=false` the user's `config.toml` or the profile gives the same key does
not leave it off: `hooks/list` shows it `trusted` and enabled. Only command hooks of the events Codex knows (`SessionStart`, `PreToolUse`, ...,
`Stop`) are taken; an `mcp_tool`, prompt or agent hook, another event, or one Codex would leave out (`onFailure: block`
on an async, `SessionEnd`, `PreModelRequest` or `PostModelRequest` hook, or a matcher Codex does not compile: it leaves
the whole group out) refuses the
start (`role pat: kit hooks guard: <file>: Notification: not a hook event of Codex's (...): its start is refused`). A
matcher is taken as Codex takes it: empty or `*` is every one, letters, digits, `_` and `|` are exact names, anything
else a regular expression. Go's regexp and Codex's regex crate differ in more places than a list of them keeps up with
(an octal `\123`, `\Q...\E`, a bare `{`, `\u{42}`), so a Codex kit hook's expression may use only the forms both
compile and read alike, and anything else refuses the start (`kit hooks guard: <file>: PreToolUse: group 0: matcher
"\\123": ...`), by `zmina kit show` and `zmina doctor` too: letters, digits, `_` and `-` as text, `.` for any
character, `( )` and `|` for groups and alternatives (none empty, groups nested at most 16 deep), `^` and `$`, one
`*`, `+` or `?` after a character, `.`, escape or group, and `\` before one of `\.+*?()|[]{}^$`; at most 1024 bytes.
So `^(Bash|Edit)$`, `mcp__(fs|git)__.*` and `apply\.patch` pass; a class (`[ab]`), a flag (`(?i)`), a counted
repetition (`a{2}`), a lazy `*?` or any other escape (`\d`, `\x41`) is refused. Events that read no matcher
(`UserPromptSubmit`, `Stop`, ...) take any. The hooks the Codex home gives every thread are switched off in a kit role's
thread, by key: every handler of `<codex_home>/hooks.json` and of `<codex_home>/config.toml`'s `[hooks]` gets
`hooks.state."<codex_home>/hooks.json:<event>:<group>:<handler>".enabled=false` (under the home's real path as well
when it is a link), and so does every other key of that `config.toml`'s `[hooks.state]` but the thread's own
(`/<session-flags>/...`) and a repo's (`<repo>/.codex/hooks.json`, `<repo>/.codex/config.toml`): Codex reads
`hooks.json` again at each thread start, resume and hook refresh, and runs a hook it finds at a key the state already
trusts, so a hook added after the start at a key trusted before it stays off too. A key is judged as Codex reads
it, trimmed of white space. All of it is read afresh at each start, and only then: a hook first trusted in the home
after a kit role started is not in its thread's config until the role's next start. The home is the role's, the
shared daemon's too, and nothing in it is changed. A `hooks.json` or `config.toml` that cannot be read or is not the shape Codex reads refuses the start, and
doctor and `kit show` say so (`role pat: codex hooks <codex_home>/hooks.json: not a hooks file: ...: its start is
refused`): a kit role never runs with hooks it could not switch off. `kit show` lists those keys (`hooks off:`,
`hooks_off` in JSON). A repo's own `.codex/` hooks are the repo's, as its `AGENTS.md` is, and stay. zmina has no hooks
of its own in a Codex role (its bridge sends the boot and the lines over the App Server), so none is switched off.

A Codex role's kit applies its `skills`, `agents`, `rules` and `hooks`; one that names `mcp` or `settings` is
refused its start rather than started without them, and `zmina doctor` fails it (`role pat: kit names mcp, which
this zmina does not apply to a Codex role yet: its start is refused`). An agent file that is not TOML, or that sets a
key past the kit rule (above), refuses the start too: the build, `kit show` and doctor read it alike (`role pat: kit
agents critic: <file> is not a Codex agent file (TOML): ...: its start is refused`).

`kit show` says `applied` (each start passes the kit) or `not started` (a name in no folder, a file not well formed:
`broken` in JSON, a Codex home whose hooks do not read too, or a Codex or Antigravity kit's kind not applied yet:
`unbuilt` in JSON), and exits 1 when not started, with
`--json` too. A role with no `kit:` starts exactly as before: a Codex one's bridge line and thread config are as they
were.

Folder trust: a Claude role with a kit that starts in its own dir, the one its `dir:` key names in the crew file, gets
Claude Code's trust question answered yes by the ticker, once per start, as a task worktree zmina made is (`trusted` in
the log, with the dir). zmina presses the keys the question asks for and writes nothing into the namespace's
`.claude.json` itself; the answer is Claude Code's to record. It answers only while the program in the role's pane runs
in that dir (tmux's `pane_current_path`), both read with their links resolved: a crew file edited while the question
waits, giving the role a kit or another `dir:`, never answers for the folder the session was started in. It covers no
other folder: not the crew's `dir:` a role inherits, not a dir the role was started in elsewhere, never the home dir or
a dir that holds it, also through a link (trusting one trusts every folder under it), and no role without a kit. A path
that cannot be resolved is not answered. Any other dialog is left to a person.

That `--setting-sources project,local` keeps the namespace's skills, subagents, commands and plugins out is Claude Code's
behaviour, not its documented interface, so each release is probed. `zmina kit probe [role]` builds the role's kit in a
temp dir of its own (never the role's `kits/<role>/`) and runs `claude -p --output-format stream-json --verbose --model
haiku --no-session-persistence` with the kit's flags and its settings in an empty folder beside it, on the crew's
namespace, with `disableAllHooks` (a probe is no start of the role's: neither the kit's hooks nor zmina's run), and
reads the session's init message. A first run, the baseline, is the same without the kit in an empty config dir of its
own, so with no login and no cost: its init lists what the release gives itself. The temp dir goes after it, as does
the project folder Claude Code makes for it under the namespace's `projects/` while that holds no file. The probe
passes when the plugin `kit` is loaded from that dir, every skill and subagent of the kit is listed as `kit:<name>`,
and nothing else is listed but Claude Code's own: no other plugin (a built-in one has the path `builtin`), no skill or
subagent of another plugin, no skill or subagent the namespace holds itself (`skills/<name>/`, or `agents/<name>.md`
in `agents/` or any folder under it, hidden ones and links followed, as Claude Code finds them, or the name their
front matter gives), no command of the namespace among the init's `slash_commands`, the only place Claude Code lists
one (`commands/<name>.md` at any depth, hidden ones and links followed, named by its path with its folders joined by
`:`, so `commands/sub/x.md` is `sub:x`, and by each path when a link names a folder too, as Claude Code lists either;
a command's front matter does not rename it), and no MCP server the kit's
`mcp` files do not name. Built-in commands, the skills `slash_commands` lists too (the kit's as `kit:<name>`) and a
command of the project folder are no failure. A namespace entry named as a built-in the baseline lists too (a
`skills/simplify/`, a `commands/compact.md`) is Claude Code's own and named as such (`skill:simplify`,
`command:compact`); with no baseline (its run printed no init message) such a shared name fails, as nothing tells the
two apart. A failed probe names each entry (`skill fibery-cli: the namespace's own`, `command sub:x: the namespace's
own`, `plugin expo (...): not the kit's`); the turn
after a passing list must answer, else the probe comes to no verdict and records nothing, as when the session reports
another release than `claude --version` or the kit does not build. Every probe that reaches a verdict is recorded, role
by role, in `kits/claude-<release>.probe.json` with the built-ins it saw (skills, subagents, commands, plugins), under a lock (`.lock` beside it) from its
read to its write, so probes run at once each keep their verdict. With no role named it probes every Claude role whose
kit this node resolves, and says why a Codex role or a role placed elsewhere is not probed. A role named that cannot
be probed, a failed probe, one with no verdict, or nothing probed exits 1.

`zmina doctor` fails a crew whose Claude roles here have a kit while the installed Claude Code has no probe that passed
recorded (`kit`: `Claude Code 2.1.340: no kit probe on this release`), and names each role whose probe failed on it.
A kit role not probed yet beside one that passed is named in the `ok` line. There is no fallback: a kit role starts on
its kit whatever the probe says, and the fail stays until a probe passes. A release doctor cannot read is a warning.

A release comes by itself, so the ticker probes by itself too: it asks claude its release every half hour at most, and when
a Claude kit role here has no probe recorded on it, starts `zmina kit probe` in a process of its own (`kit-probe.json`
beside the crew file keeps the release and the time; the tick log says `kit: Claude Code 2.1.340 has no probe of …:
probing`). A probe that recorded nothing (no login, a plan at its limit) is started once more 6 hours on. A role whose
probe is recorded, failed too, is not probed again: mend what it names, then `zmina kit probe <role>`.

### Codex roles

Roles default to `runtime: claude`. Set `runtime: codex` for selected seats in the same crew:

```yaml
# codex: /opt/bin/codex  # optional executable; default codex from PATH
roles:
  dispatcher: {}
  dev:
    runtime: codex
    # codex_transport: shared             # shared CLI daemon; default stdio
    profile: deep-review                  # ~/.codex/deep-review.config.toml
    # model: your-model-id                 # optional override of the profile
    reasoning_effort: high
    # service_tier: priority              # Codex's fast mode, 2x the price; default: the normal tier
    sandbox: workspace-write
    approval_policy: on-request
    resume: always
    # codex_home: ~/.codex  # config, skills and authentication; default ~/.codex
    # args: [-c, 'model_verbosity="low"']  # extra App Server arguments
```

By default the adapter runs a dedicated `codex app-server` over stdio inside the role's tmux pane.
The bridge (`zmina _codex`) runs no session-start hook, so the role's boot names the start's tag (see Delivery: the
agent's own channel); it is never an argument (`ps` shows those to any local user): zmina writes it to
`<crew state>/codex/boot/<session>` (0600, in a 0700 directory) as the role starts, the bridge's `--boot-file` names
it, and the bridge reads and removes it before anything else and sends it to Codex over the App Server's stdin. A
start that fails removes it; a bridge whose file is gone does not start.
With `codex_transport: shared`, the bridge connects by WebSocket
to `<codex_home>/app-server-control/app-server-control.sock`, using the already running managed daemon
(`codex app-server daemon start`). Start the daemon from a plain shell, not from a role's tool: it and every seat's tool
on it keep the starter's environment (`ZMINA_ROLE`, `CLAUDE_CODE_SESSION_ID`, `TMUX`), so a seat's command would act as
the starter (the thread still names its session, see Task results). This shares a CLI daemon between protocol clients; it does not attach to the desktop app's private
App Server. Desktop/mobile access only works when their connection reaches this exact daemon. A running
desktop app and CLI daemon can share one Remote Control registration and conflict with HTTP 409
("Remote app server already online"). Do not enable/restart Remote Control as an automatic repair:
first identify which server the phone uses. Enabling/disabling CLI Remote Control can restart its daemon.
A standalone server holds a separate writer lease and can cause "Another Codex session is using this task"
when opening the same thread from the app. Stop the idle role, change its transport, then resume it to
move that thread to the shared daemon. Do not set `args` in shared mode: use role fields/profile for
per-thread settings; global server flags belong to the daemon. `down` disconnects this role, not the daemon.
The daemon's tool processes run in the environment of whoever started the daemon, another role's `$ZMINA_ROLE` among it, so each seat's
bridge passes its own `$ZMINA_ROLE` and `$ZMINA_CREW` with every thread start and resume (`shell_environment_policy.set`, over the profile's and the kit's):
a seat's commands are its own whatever the daemon was started with. A restart brings that to a thread started before. A tool with no `$ZMINA_ROLE` (a daemon started clean,
before the restart) is told by its thread: zmina takes a command whose `$CODEX_THREAD_ID` is a seat's live thread as that seat's
(`task done`: its review, done note and hand-out check; so do `ack`, `note`, `todo`, `lesson`, `watch ack`, `inbox` and the notes of what a role read; and the name a change of the crew file is kept under in `crew history` and the log: `seat`, `retire`, `crew history --restore`, plus the `retention` and refused-`screen-rules.yaml` events). A thread no seat runs now
(a child thread, a seat whose record lags, the owner's own Codex) cannot be told from the owner by its environment: in a crew that has a seat
with `codex_transport: shared` it acts as `codex-thread`, a name of no role, which holds none of the owner's authority (a refusal says to run the
command from a plain terminal, which carries no thread; `task accept --role` still names the seat it claims); in a crew with no such seat it is the owner's hand, as ever, except for what only the owner's hand runs: `org set`, `org push`, a restore that changes `org:`, `rules:` or `rank:`, `crew push`, `crew pull`, `crew source <path>`, `seat move`, `rules set`, `rules resume`, `node drop` of any line, `lesson revert` and `plugin deliver` ask every crew of the node, and refuse a Codex session while one of them does not read (see Organization). So do the owner's own answer on the todo (`--from hand`, `--from ui`, or none from what is taken for the hand) and a plugin's voice (`--by`): a Codex session any crew of the node could own is no owner there (see Todo).
A Codex seat runs on the normal service tier (`service_tier: default`) unless its role or its profile names one:
`service_tier: priority` is Codex's fast mode, twice the price (`zmina usage` prices it so). The owner's global
`service_tier` in `<codex_home>/config.toml` never reaches a crew: zmina passes the tier with every thread start and
resume, and `attach` passes the same one to the native TUI. Restart a seat for a change to reach its thread.
The server reads the Codex home configuration, then applies the selected profile and explicit role settings. `args` are App Server
flags, not interactive Codex CLI flags. `profile` loads `<codex_home>/<name>.config.toml`, using top-level
TOML keys as in current Codex CLI profiles (letters, digits, hyphens and underscores in names). Missing or
invalid profiles fail before starting the role. Profile contents go over stdio rather than in process
arguments; TOML parser errors do not quote configuration values.
The adapter supplies the profile through App Server's per-thread `config` overrides, also on resume:
explicit role settings > kit (a role with `kit:`, laid over the profile: Kits above) > profile > the server's
base/project configuration. This differs from native CLI's
project-over-profile precedence. Use absolute paths in profile settings that name files. Profile-specific
settings apply to the thread; global server/account setup still uses `codex_home`. Existing Claude roles
keep their configuration and flags.

`up`, `send`, `queue`, `attach`, `down`, scheduling and task worktrees use the same commands for both
runtimes. In mixed crews every role's boot includes the instruction to use `zmina send <role> --when-idle <text>`
for inter-role messages: Claude SendMessage cannot reach a seat that does not run Claude Code (a Codex one). Restart existing Claude roles after
switching the crew to mixed runtimes so they receive that instruction. Codex idle/busy/waiting, thread ID, context and turn errors come from protocol events, recorded
atomically under the crew's state directory in `codex/`. `resume: always` resumes its recorded thread;
switching runtime starts a fresh conversation. Put a role and its copies down before changing `runtime`
or `codex_home` / `profile` / `codex_transport` with `seat set`.

`attach` on a shared Codex role opens the full native TUI with `codex resume <current-thread> --remote unix://`,
using the role’s Codex home, profile, explicit model/effort/policies and current working directory. The bridge
stays subscribed to the same daemon thread: human turns reach zmina and queued bridge turns appear in the TUI.
No task body or new prompt is sent by attach. Exit the TUI to leave that client; it does not stop the bridge.
Selectable approval policies pass as exact `-c approval_policy="…"` config values, not the narrower
`--ask-for-approval` enum. Native CLI 0.166 rejects explicitly selecting `untrusted` through either
interface. For that role policy, attach rejoins the existing daemon thread without an approval override,
retaining its server-side policy instead of mapping it to `on-request`/`never`. Keep the role alive and
change its configuration only while it and its copies are down. A retired explicit `untrusted` setting
in local Codex config/profile files is an upstream client configuration error, not automatically rewritten.

`attach --raw` opens the original tmux bridge for debugging. For `codex_transport: stdio`, bare `attach`
refuses with a scoped `attach <role> --raw` command: a dedicated server cannot share the live thread with
the native TUI. To change transport, stop the role and its copies first, select `shared`, start the daemon
in the same Codex home and start the role again. Bridge console commands: `/compact`, `/clear`,
`/exit`. Approvals show the request details: type `y`, `n` or `cancel`, then Enter. From 0.180 Codex answers the
approvals of a `workspace-write` role by itself (`approvals_reviewer: auto_review`) when no configuration names a
reviewer; the bridge therefore starts and resumes its thread with `approvals_reviewer = "user"`, so they are asked here.
To let Codex review them, set `approvals_reviewer = "auto_review"` in the role's profile or in `<codex_home>/config.toml`:
a reviewer named there is kept. Restart a role for it to reach its thread. Other server requests
require their explicit JSON result. Queued tasks wait while a request is open; they never answer it.
`down --clear` discards the console draft and exits even while a request is pending.

An App Server `already has an active writer` failure names the requested/current thread and explains that
an external standalone Codex client holds it. Close that client, then retry up/resume. Human clients must
reach the same daemon through `zmina attach <role>` or `codex resume <thread> --remote unix://` with the
same `CODEX_HOME`; plain standalone resume can take the thread away from the bridge. Zmina reports the
conflict without killing another client or stealing ownership. Other RPC errors keep their original detail.
The bridge prints this startup/resume diagnostic in its console (`peek` / `attach --raw`).

The cockpit Terminals page remains the existing text/bridge view; it does not launch the native TUI or
create another thread writer. Native shared TUI attach is the local CLI command described above.

Claude Remote Control, Claude tool names (`drop_tools` / `keep_tools`), `skills` and `output_cap` do not apply to Codex.
A Codex role's own `drop_tools`, `keep_tools`, `skills`, `output_cap` or `remote_control: true` is rejected; crew `drop_tools`, `skills` and `output_cap` apply only to Claude
(doctor does not warn of them).
Configure Codex tools/permissions in its configuration. Codex token accounting feeds the same `usage`, task cost, UI totals and budget notifications as Claude.
Snapshots live under the crew's `codex/usage/` directory and survive `down`, role removal and runtime changes.
Duplicate notifications/resumed history do not add spend. Cost uses the resolved model, cache reads, output
(including reasoning once), service tier and per-response long-context tier. Prices are API-equivalent
estimates, not a ChatGPT subscription invoice. Accounting begins with this adapter; older Codex history,
independently started child threads and non-token tool charges are not imported.

Codex cache-write counters do not report their retention lifetime. Such writes remain visible in JSON's
`write` field but leave that response unpriced unless the matching model entry in `prices.json` sets an
explicit `write` rate (dollars per million tokens; also set it in `over` for long-context writes). Unknown
models/providers, unrecognized speed tiers and aggregated snapshots whose per-response pricing cannot
be recovered remain `unpriced`; totals never pretend those tokens were free. `prices.json` overrides a
whole model entry, so include its input/output/read rates and any long-context/speed tiers too. `doctor` checks the executables
needed by the crew, including Codex App Server support.

A role runs `claude [--model m] [args] [<kit flags>] [--settings '{"crossSessionInbound":"accept"}'] [--disallowedTools=<tools>]
[--resume id] --name <session> "<boot>" [--remote-control <session>]` in its dir, with `CLAUDE_CONFIG_DIR`, `ZMINA_ROLE`, `ZMINA_CREW`, `SLASH_COMMAND_TOOL_CHAR_BUDGET` (with `skills.listing`), and the caller's PATH
less directories under the temp dir (a terminal's per-window shims, such as cmux's, vanish with the
window and would wrap claude in that window's hooks),
on top of the tmux server's environment minus what ties a process to another session or terminal
(`CLAUDECODE`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_MESSAGING_*`, `TMUX`, `CMUX_*`, …), the cockpit's
secrets (`ZMINA_UI_*`) and `drop_env`; provider settings such as `CLAUDE_CODE_USE_BEDROCK` pass. A role open to
Remote Control is reachable from claude.ai/code and the phone under its session name. A role starts with
`--remote-control` when its own `remote_control` key says so, else when it is the dispatcher (unless its own key says
false), else by the crew's key, else by default; never a Codex role. `zmina doctor` names the roles that start with
it. `remote_control: false` is a requested start policy only: zmina leaves the flag out, and Claude's own auto-connect
(`remoteControlAtStartup` in a user or managed setting) may still open the session; zmina neither overrides nor sees
that. `zmina seat remote <role> on|off` writes the role's key (a copy is refused: it runs on its role's) and, for on,
opens a running session at once: `/remote-control <session>` is queued, one at a time, and typed when it is idle with
an empty input line, no restart; dropped unsent when the session is open by then. Off withdraws one still waiting; an
open session is not closed from outside: its next start goes without the flag.

### Antigravity roles

`runtime: antigravity` runs a seat on Antigravity (`agy acp`) behind a bridge of zmina's, as a Codex seat runs behind
its own. `up`, `ls`, `send`, `queue`, `restart` (with `--continue` too), `down`, copies, schedules and worktrees work as
for a Codex role. It uses the owner's own agy login and home (`~/.gemini`): its pane gets `ZMINA_ROLE`, `ZMINA_CREW`,
the path and the locale, no `CLAUDE_CONFIG_DIR` or `CODEX_HOME`.

```yaml
# antigravity: /opt/bin/agy  # optional executable; default agy from PATH (a per-node key too)
roles:
  dispatcher: {}
  architect:
    runtime: antigravity
    model: your-model-high        # an id from `agy models`; the id names the reasoning level
    mode: auto                    # accept-edits | auto | plan; default: agy's own
    sandbox: workspace-write      # workspace-write: agy --sandbox; danger-full-access or none: no sandbox
    approval_policy: on-request   # on-request (default): asked in the bridge; never: --dangerously-skip-permissions
    resume: always
    kit: {skills: [review], rules: [house], mcp: [tracker]}
    # args: [--add-dir, /extra/path]  # extra agy acp flags
```

An Antigravity role takes `model`, `mode`, `sandbox`, `approval_policy`, `resume`, `kit` and `args`; the crew file
refuses the rest by name. `sandbox: read-only` is refused (agy has no read-only mode), as is any other value than
`workspace-write` and `danger-full-access`; `approval_policy` is `on-request` or `never` (Codex's `untrusted` and
`on-failure` are refused). Codex's own keys (`codex_transport`, `codex_home`, `profile`, `service_tier`,
`reasoning_effort`) are refused: agy names the reasoning level in the model's id. Claude's (`drop_tools`,
`keep_tools`, `skills`, `output_cap`, `remote_control: true`) are refused as on a Codex role. `mode` belongs to
Antigravity alone: a Claude or Codex role that sets it is refused.

An Antigravity role's kit applies its `skills`, `rules`, `hooks` and `mcp`. Each start builds `kits/<role>/`: `skills/<name>`
linked into `.agents/skills` of the dir it starts in, as a Codex role's are (agy reads a workspace's skills there),
`rules.md`, and `antigravity-config.json`, `{"rules": "<text>", "mcpServers": [...]}`, which its bridge reads
(`--kit-config`): the rules go on the session's system prompt, the servers into each session's start and resume as
ACP's list (`{"name", "command", "args": [...], "env": [{"name", "value"}]}`, or `{"type": "http", "name", "url",
"headers": [...]}`). A server agy acp cannot be given as written refuses the start, by name: another type (`sse`), a
key besides those, a `${...}` (Claude Code expands it, agy would not). A kit naming `agents` or `settings` is
refused its start (`role pat: kit names agents, which this zmina does not apply to an Antigravity role yet`). agy's
built-in skills and the user's `~/.gemini/config` stay beside the kit's (`kit show` says so).

Its `hooks`, Claude Code's hook files, are translated into agy's: `kits/<role>/hooks.json` holds one agy hook,
`zmina-kit:<role>`, and each start copies it to `.agents/hooks.json` of the dir it starts in (a copy: agy does not read
that file through a link; its path goes into zmina's block of the repo's `info/exclude`, as the skills' links do). A
start whose kit dropped its hooks removes zmina's file (`kit-hooks-removed` in the log). agy reads one hooks file per
workspace, so a `.agents/hooks.json` of the dir's own, or another role's, refuses a start with kit hooks by its path and
is never touched. Events: `SessionStart`, `UserPromptSubmit` (agy's `PreInvocation`, run before a turn's first model
call only), `PreToolUse`, `PostToolUse`, `Stop`. A tool matcher is `""` or `*` (every tool) or names joined by `|` among
`Bash`, `Read`, `Write`, `Edit` (agy's `run_command`, `read_file`, `write_file`, `edit_file`). Each handler runs
zmina's adapter (`zmina _agyhook`, hidden), which gives the hook's command what Claude Code would on stdin (the tool
under its Claude name and keys), with `CLAUDE_PROJECT_DIR` and `CLAUDE_PLUGIN_ROOT` (the kit dir), its `timeout`
(default 600 seconds), and tells agy its answer in agy's words. What differs from Claude Code: `SessionStart` runs only
for a new session (`source` is always `startup`); `tool_response` is agy's result text; a PreToolUse `allow` or `ask`
does not change agy's own permission prompt (a deny, exit 2 or `continue: false` denies the call; `updatedInput`
rewrites it, a key agy's tool has no argument for denies it); PostToolUse context and a block's reason are appended to
the result the model reads; a Stop block continues the turn (agy stops after 11). A start is refused, naming the file
and event, for what would not run as written: another event (`SessionEnd`, `Notification`, ...), another tool or an
expression in a matcher (`mcp__.*`, `Edit.*`), a `SessionStart` matcher without `startup`, a hook not of type
`command`, an `async` one. `kit show` names the translated file.

The bridge (`zmina _agy`, hidden) runs `agy acp --stdio` in the role's pane: `zmina _agy --bin <agy> --session
<session> --role <role> --state-dir <crew state>/antigravity [--kit-config <kit>/antigravity-config.json] [--resume
<id>] [--boot-file <file>] [--model m] [--mode m] [--sandbox s] [--approval a] -- <args>`. The boot, which names the
start's tag, is written 0600 under `<crew state>/antigravity/boot/` and named by `--boot-file`, never on the command
line; the bridge reads and removes it and gives it as the session's first prompt. Its record
`<crew state>/antigravity/<pid>.json` is the role's status (`busy`, `idle`, `waiting` while a permission is asked),
session id and context; zmina's lines go to its inbox `<crew state>/antigravity/inbox/<session>/` and wait there while
a turn runs or a permission is asked. A permission waits at the console for `y`, `n` or `cancel` (Ctrl-C cancels the
turn). Console commands: `/clear` (a new session), `/exit`; any other line, slash commands too, is a prompt for agy. `args`
carrying `--sandbox` or `--dangerously-skip-permissions` is refused: they come only from `sandbox` and
`approval_policy`.

`zmina attach <role> --raw` opens the bridge console in the role's tmux pane; a bare `attach` of an Antigravity role
says so (agy has no client that can share the bridge's session). After `zmina down` the conversation goes on in agy
itself: `agy --resume <session-id>` (`zmina ls --json` names it); while the role is up, leave it to the bridge.

The bridge journals each turn's usage, as agy gives it with the turn's answer, under the crew's
`antigravity/usage/` directory; it feeds `usage`, task cost, UI totals and budget notifications as Codex's does, and
survives `down`. A turn is priced under its model's family (`gemini-4-neon-high` as `gemini-4-neon`, an orchestrator
as the model it names): Gemini at Google's paid API rates, output with its thinking, a cache write at the input rate;
a `claude-*` model agy runs at the Claude API's rates, its cache writes as five-minute writes.

### Delivery: the agent's own channel

With `delivery: native` (the default) zmina gives a role its lines on its agent's own channel, not typed into its
input line: a Claude session's inbox socket, a bridge's inbox (below). For Claude, zmina posts the role's lines — signals, task packets, `zmina send`, alarms,
release notices — to the session's own inbox socket (Claude Code's cross-session messaging, v2.1.224 or later,
`messagingSocketPath` in its registry entry), not into its input line. The line arrives as a message from another
session, shown apart from what the owner types: a draft in the input line neither blocks it nor gets sent with it,
no Enter has to land, and the role does not read it as the owner's words. A role started this way gets zmina's
`--settings` (`crossSessionInbound: accept`: a session that bypasses permission prompts would otherwise hold such a
message behind an approval dialog). With the dialog gone, any session the
role's inbox is reachable from — the owner's local sessions in the namespace, and with Remote Control the account's
sessions on other machines — can message it, and its message reads like zmina's (`[zmina] …`, a role's name, a
session named zmina: all text a sender writes). So every line zmina posts starts with `[zmina:<tag>]`: twelve random
characters made at each start, in no command line (`ps` shows those to all) and no line the log shows. Whatever
shows a seat's screen or conversation to another (`zmina peek`, `--raw` too; the cockpit's peek and history, from any
node; Chat; a dead seat's last line in `ls`; the recovery pack) shows a tag as `[zmina:…]`, so a peeking seat never
learns it; only `zmina ui`'s live terminal is the pane itself, as `zmina attach`. Claude Code drops a message identical
to the sender's one before it, and every post is zmina's: the same text posted to the same session again (a hand-off
refreshed, a nudge, a signal said again) carries `[again <n>]` behind the tag, n counting the times in a row
(`last_post` in `state.json` keeps a digest, never the text); another text or session starts over, and a post that did
not arrive does not count. Every reader of a posted line (the
transcript's, Chat's) takes the mark off with the tag. The
`SessionStart` hook (`zmina pending --brief`) tells it at start, resume, compaction and clear — this start's, saved
before the session runs — and, the rule printed, records the session and a digest of the tag (never the tag) in
`hooks/<role>.tag.json` (0600; a start removes it). Until a record names the session a line would go to and this
start's tag, the role's lines wait in its queue, posted and typed alike (typed, they would pass for the owner's own),
and `zmina send` says the session was not told its tag yet. A compaction replaces the context that was told: a record
made before the latest one is no evidence, save its own `compact` hook's. Claude Code runs that hook before it writes
the boundary, so the hook records the newest boundary it saw, which must be the one before the latest when that is
read, and the record must fall within the time the latest boundary says the compaction took; a boundary that gives no
time counts it only when the one before is read and is the hook's, or the transcript was read whole with none earlier.
A record seen stale is copied to `hooks/<role>.tag-stale.json` (`tag-untold` in the log) and stays no evidence once
that compaction is no longer read; zmina never writes the hook's record, so a newer hook is never written over. Not
held: a slash command, typed as ever, and the owner's own line (a receipt for its words and his card both, never a
receipt alone), which goes alone where it stands, the held lines staying put. A role an earlier zmina started, whose
command named the tag, has its process asked once (`ps`) while no compaction is read — when the transcript is longer than the end zmina reads, it is read whole for an older one — and is recorded the same way; such a record an earlier zmina wrote from the end alone is checked against the whole transcript once a run, and one with an older compaction is kept stale like any other. A
hook that tells it late lets the lines go then; one that never does (missing, failed, or not after a compaction) is told
to the dispatcher (below). The boot line says that a message without that exact tag, or inside a `<cross-session-message>` wrapper (how
Claude Code shows another session's `SendMessage`), is that session's request under the usual peer rules, never
zmina's line or the owner's approval. zmina's lines are still not the owner's approval either: his decisions are in the ledger
(`zmina todo ls`, `zmina task show`, `zmina log`), and the line of zmina's that gives a role the owner's answer to its last question
says it is recorded there (see Plugins: a turn's question). A role started before
the tag (no tag in its state) is typed into until its next start. A posted line counts once the session's transcript shows its
message id (`origin.msg_id`); until then the next one waits, as a typed line waits to land. Posted lines go, like typed
ones, when the role is between turns, never into a dialog — except the dispatcher's, below.

The dispatcher gets one post for everything that waits for it, a line each: its own queued line (the recovery line
after a trim), this crew's signals on one line, every other crew's line on a line of its own, the notices last
(`[zmina] FYI released designer after 31m idle`); the tag opens the post once. A remote body holds no line break, so no
part of it can start a line that reads as zmina's. A post carries at most 12 KB; what does not fit goes in the next.
A queued line no post could carry (`zmina send --when-idle` takes any length) goes as its head and `… (+N chars,
full: zmina lines show <id>)`, its whole text stored in the crew's inbox and its `(zmina S-n)` tail kept. A post
given back to the queue (its conversation ended before it showed), or kept as failed and retried, goes back item by
item where each waited — its own line to its queue, each signal to the signals with its S-id at its head, the notices
to the notes — so its receipts still follow those ids, and an item acked meanwhile stays out (one ack drops its own
item, never the rest of the post). A typed line to the dispatcher that never landed goes back the same way.
A boot line queued after a clear goes alone, first: the lines belong to a dispatcher that knows its job. With
`delivery_mid_turn` (default true) the dispatcher's lines that wait for an ack — crew signals, other crews' lines —
also go while it is in a turn: Claude Code queues a message that arrives mid-turn and puts it into the turn at its
next tool call (a turn that ends first starts the next one with it; an interrupted turn, Esc, keeps it queued and
starts the next turn with it). Never into a dialog (status `waiting`), never to a Codex dispatcher; its notices and
its own queue wait for the turn's end. `zmina send dispatcher --when-idle --signal` posts at once when the dispatcher can take one, not at the next
beat; a task result's notice is an FYI line (below) and goes with it, or by itself 90 s later. So do the other
commands that queue a line for a role: `zmina send dispatcher --key` and a `todo answer` (a note for the dispatcher), `zmina send
--when-idle`, and the task's handoff packet (`task new`, `task set --role`, `task handoff --queue`, `later take`). Each
runs the beat's delivery for that one role before it returns, under the same lock and by the same rules (up and
booted, between turns, no dialog, no draft in a typed role's input line, the line before it shown or landed, a failed
try or a slash command far enough back: see The ticker): a role that can take the line has it as the command ends,
one that cannot keeps it queued for the beat, which stays the safety net. The pass starts no role, trims nothing,
tells nobody again, sweeps no record and does not count as a beat; one that fails never fails the command. A packet
line already posted and not yet seen is not queued a second time.

Any other role on its own channel gets what waits in its queue as one post too, not a line a pass: the longest run from
the head of its queue of lines that may be read together, numbered in the order they were queued (`1. …`, `2. …`, one to
a line of the message), each line with its own text and its `(zmina S-n)` tail, so each id is acked by itself. One waiting
line goes as it always went, whole and unnumbered. A run is at most 8 lines, and the message at most the 12 KB a post to
the dispatcher carries: the run ends before the line that would pass either, and before a line of the same words as one
already in it. Never joined — each goes alone when it is first in the queue and ends the run before it when it is not: a
slash command (typed), the rename a start queued, the owner's own message from Chat (typed to a Claude role; never joined
to a Codex role either), the boot line, a line only its conversation may read (the release and restart requests, the
recovery pointer), a task's packet, and a line stored whole in the inbox and sent as its head and `… (+N chars, full:
zmina lines show <id>)` (`inbox show`, its old name, in a line queued before it). The post is one record whose parts are its lines: the log has one `posted` event that says how
many lines it joined (`3 lines joined: 1. …`), and one `seen` event for each line when the conversation shows the post
or the bridge takes its file; each line's delivery card is accepted and seen with it, and `zmina lines ls` lists the
post as its lines, one row each (`2 of 3 in one post`) with that line's facts. What happens to a post happens to its
lines one by one, as for the dispatcher's post: one the conversation never showed is kept as one failed record that keeps
its lines, and `zmina lines retry` puts them back at the head of the queue as separate lines, in order; one whose
conversation ended before it showed goes back the same way, ahead of what was queued since; an ack takes its own line's
id and no other; a post that could not be made at all fails its first line only, after that line's tries, as when it goes alone, and leaves the rest waiting (a line acked before the post goes back stays out of it, and the record closes once every line is
acked); a post whose write broke after it started is followed as a whole, never posted again, and one that never started
is tried again and then kept as failed, all its lines in one record. What holds the first line holds the post: a line
that failed a moment ago waits its gap, a turn that ended on an API error holds the queue. Typed delivery stays a line a
pass, except for a doorbell (see The doorbell).

A posted line does not wait for the beat: zmina's settings also carry a `Stop` hook, `zmina _turn-end --role <role>`
(timeout 5 s, output to `/dev/null`, `|| true`). It reads the session id, starts a detached copy of itself and returns
in milliseconds; the copy waits up to 10 s for that session to go idle, then posts under the lock what the beat would
post now — the dispatcher's signals, then the role's queue: its first line, with the lines that join it — by the same rules (booted, between turns,
the line before it shown). It never types: a slash command, a role typed into, a session that stays busy (a
background shell) wait for the beat as before. So a role's next line, its first after the boot included, goes about a
second after its turn ends (`posted … by turn-end` in the log). Before it returns, the hook also keeps the question the
turn's last reply holds, if any, in `hooks/<role>.turn.json` (see Plugins: a turn's question), under no lock and only from the
role's own environment, at the end of every turn (a reply that asks nothing leaves a record with no text); `_stop-failure` (below) and the
role's own `SessionStart` hook after a compaction or a clear remove it. The hook prints nothing and never blocks or continues
a turn, so it adds no tokens: Claude Code records only a `stop_hook_summary` line, which is not sent to the model. A
compaction ends no turn and runs no `Stop` hook, so the same command is also a `SessionStart` hook for the source
`compact`: what waits goes once a compaction is over, without the 15 s wait after a slash command (see The ticker). A role started by an earlier zmina has no such hooks until its
next start. The beat tells the dispatcher once per session of a role on its own channel that runs without zmina's
hooks or with those of a zmina whose executable is gone (`… its lines wait for the next beat after each turn …`), or
whose session its hook had not told its start's tag by the end of its boot (`designer: was not told its start's tag by
its session-start hook (…): its lines are held, posted and typed alike, … (N waiting); restart it … zmina restart
designer --continue`, which also works from the role's own session); `zmina doctor` names each such role past its boot
(`holds`, a warning: `designer: its session was not told its start's tag …: its lines are held, N waiting; restart it on
its conversation: zmina restart designer --continue`): after an upgrade from a zmina that kept no tag record, a role
compacted before it is one, until that restart. zmina records the hooks each start gets, and asks
the process (`ps`) of a role an earlier zmina started.

The settings also carry a `PermissionRequest` hook, `zmina _permission-request --role <role>` (timeout 5 s, output to
`/dev/null`, `|| true`). For an `AskUserQuestion` it writes the questions and options as the tool had them, with the
session id and the time, to `hooks/<role>.question.json` next to the crew file (one write replaces the last); any other
tool's call it adds to `hooks/<role>.permission.json` (mode 0600), which keeps the role's last 8 calls: the tool, its command or
path on one line (a break of it shown as `⏎`) cut to 1000 characters, a shell call's description, `subject_cut` when that is not all
of the call or folding changed more than the space at its ends, a sum of the whole input, the session and the time. It is what a
plugin is shown of a permission prompt (see Plugins) and what the cockpit shows under it, so it is written whether the crew has
plugins or not: **the commands waiting for approval stay in that file** until later calls push them out, a day passes, or the role
starts again (its start removes the file), and a command may carry a secret. A call it must let go of is remembered by its time
(`lost`), so a prompt whose call it may have lost is not told. Input that is not a call records nothing. It prints nothing, never allows or denies, and exits 0 on any error, so it neither settles
nor breaks the dialog. `zmina ls --json` and the cockpit take the role's `dialog` from that file while the session file
says it waits on a question (`waitingFor: input needed`), the file is of the current session and was written within 1 s
of that wait's start; otherwise the screen is read as before. Where the screen reads as a dialog too, the file is used
only if the screen's question says the recorded first question's words and the choices are the same: the words are the
file's, the choices, cursor and id the screen's. Anything else — a call's next question, even with the same choices — is
the screen's dialog as it is. Of several questions in one call the first is shown, its words ending `(and N more after
this one: …)`; a multiple choice says `(several can be chosen)`. `choose` still answers by the dialog read from the screen,
the file's choice order not being proven to be the screen's numbering: a dialog only the file describes (an id no screen
has) is never answered blind. A file is never deleted while its role runs, a stale one is ignored; a role's start removes
its records (the question's, the permission's, the failure's and the turn's).

A turn that ends on an API error runs no `Stop` hook, so the settings carry a `StopFailure` hook too, `zmina
_stop-failure --role <role>` (same timeout and silence). It only records: the error's code and the words Claude Code
showed for it (and its `error_details` when it has them), as given, with the session id and time, to
`hooks/<role>.failure.json`, and one `failure-hold` event in the log. It also removes the role's `hooks/<role>.turn.json`. It posts and retries nothing. When the record is
written it is sorted once, strictly, into `transient` (the default), `limit` (with its reset time) or `account` (the owner
mends it), and kept so (`kind`, `reset`). While that record is of the role's current session and the session has been idle
since that turn (within 1 s of the record), no line queued for the role — the dispatcher's signals and notes too — is posted
or typed, by the beat, the delivery pass or a turn's end, and `Waiting` leaves the role out: a session that keeps failing does
not take its whole queue at a line a second. The wait is a time, by kind (5 minutes; 30 for an account error; until a limit's
reset): see Failed turns. `zmina ls` shows `idle (last turn ended in an API error: <text>)` meanwhile, and `--json` has
`turn_error`; the next turn takes it away. The dispatcher hears it once, as for a role without the hook (see The ticker).

A role started by an earlier zmina has neither hook until its next start and shows what the screen and transcript show.

A start also records the zmina version that made it. After an install the roles keep the hook command lines the
earlier zmina wrote and run them with the new executable: the hidden commands and flags those lines name
(`pending --brief`, `_turn-end`, `_permission-request`, `_stop-failure`, `_read-guard`, `_limits-tap`, `_context-check`, `_twin-feed`, the `_codex`/`_agy` bridges' flags) stay valid across versions, a renamed one
keeps its old name. A Codex role's bridge and a running `zmina ui` keep the earlier zmina's code until they are started
again. `zmina doctor` says which (`versions`): a cockpit or a Codex bridge of another version warns, Claude roles
started by another version are listed without a warning; `zmina restart <role> --continue` starts one with this
zmina. A `zmina ui` that finds the cockpit running says so when that one is of another version. The ticker pushes through the owner's `notify` command (`notify_on: version`, on by default) what runs another zmina's code (`version: ...`, `version-skew` event), never a dispatcher note: the cockpit and
each Codex bridge, once a day for each while it lasts (`versions.json` next to the crew file keeps when); Claude
roles are not told, their hooks keep working.

The ticker also tells the dispatcher when a filesystem of the crew is nearly full (`disk: ...` health note, `disk-low`
event): the one under the crew's directory or under the Claude Code config, once it has less than 1 GiB or 2% free
(whichever is smaller), with which one and how much is left; again after 6 hours while it stays low (`disk.json` next to
the crew file keeps when), not when it recovers. A beat that cannot write that file says it at most once in its process
and returns.

`go_cache:` has the ticker keep the machine's Go build cache under a cap; off unless the crew file gives one. A block,
`{max: 12G, every: 1h, holds: [~/.cache/x/run-<n>.lock], hold_slots: 4, dir: ~/gocache}`, or a size alone
(`go_cache: 20G`; M, G, T, 256M at least). The beat measures the cache (`dir`, else `$GOCACHE` in the ticker's environment, else `go-build` in the
user's cache directory: set `dir` when `GOCACHE` comes from `go env -w`) at most once an `every` (1h, a minute at least).
Past `max` it takes, all without waiting, every slot of the machine's test turn (`tools/testturn`, at least 16, so a run
with more slots than the ticker's own waits too) and an exclusive lock on each file `holds` names, made when it is not
there: a `<n>` stands for the slots 1 to `hold_slots` (4, or a higher one whose file is there), so a check that would
start on a slot not yet made finds it held too; never a glob, which could hold only what is there. Then it measures
again, and leaves a cache that is under `max` by now; else moves what `go clean -cache` removes (the two-hex-digit
subdirectories and `log.txt`, only in a directory with Go's `README`) into a trash directory beside it, gives the turn
and the locks back, and has a process of its own delete the trash. A slot or a lock held, or a run waiting for the turn,
and the beat tries again on the next one. **The turn covers only what runs inside it** (`make test-fast`'s go test):
vet, lint and a check script's own steps run outside it, so a crew whose checks build on this machine names their lock
files in `holds` (`flock(1)`, `lockf(1)`); without them the trim can land under such a step. A trim is a `go-cache`
event and a tick line; `go-cache.json` next to the crew file keeps the last measure, the last trim and why the last try
waited. A build outside both (a `go test` by hand, gopls) is not seen.

Typed into the input line as before: a slash command (a posted one is plain text), the owner's own message from Chat
(below: his own turn, never another session's message), a role whose `args`
pass their own `--settings` (zmina's are not passed: a warning), a role with `delivery: tmux`, a role started by an
earlier zmina (no settings: until its next start), and a session with no inbox socket or another `peerProtocol`.
A post that never started is tried three times, at least 55 s apart (a try a minute at the beat), then kept as failed; one whose write broke after it started is
followed like a posted line (`post-broken` in the log: the role may have it), never posted again. A posted line an idle session never shows within 10 min is kept as failed (`posted to its
inbox socket, never seen in its conversation (held or dropped); inspect before retry`); one that went to a
conversation that is over (the role restarted, was put down, released or ended, or a `/clear` started another in the
same process) goes back to the head of its queue, once. A session that is gone (below) drops, with event `dropped`, what
it alone was meant for — the boot line a clear queued, the release and restart requests, the pointer to a recovery
pack — where a conversation that only changed under a process that lives (a clear) gets them back: it has no boot of its
own, and a boot given back is known as the boot again. A role counts as ended when two beats in a row find it
not up and no session of its name lives in the registry (a down by command counts at once), and when a new start
replaces its session; one beat that cannot see it settles nothing. A line posted to a Codex bridge's inbox that no
bridge has taken yet stays posted: its file waits for the next bridge, and is neither queued again nor aged out — unless
it meant the session that is gone alone, when its file is withdrawn with it (and an ack withdraws the file of the line it
clears). A posted boot is known by its record, not by the queue, which forgets it once posted. A line
typed and not yet seen to land goes the same way when its session ends: dropped, never typed again; a tracked one stays
in the acks and is said again. A record that nothing settled does not stay for ever: one posted or typed more than 24
hours ago for a role the beat found up, or kept as failed more than 7 days ago, is dropped by the beat (after it has
looked whether the line showed or landed; a role that is not up, or that tmux did not answer for, is left alone, and so
is a typed line still sitting in the input line; the first beat after a gap of more than 5 minutes drops nothing by
age), with one event (`delivery-aged`)
and one `FYI` line to the dispatcher that name how many, of which kinds and which ids; lines waiting in the inbox of a
role that is down are not touched. `zmina lines ls` shows posted lines not yet seen and failed lines with their age (a joined post as its lines, each on its own row). An
ack takes a line out of every place it stands, failed and posted included, and a typed one once it has landed (one still
in the input line is finished by the next delivery, which presses Enter again or clears the input; the ids acked are
recorded on it, and it is closed without a failed mark only when every one of its ids was acked by name, not when one is
merely missing among the acks); a post to the dispatcher made of several items is cleared when all of its signals are
acked, and while a note or an `FYI` line is in it, it is left to show or go back as it was.

A Codex role's bridge keeps an inbox, `<crew state>/codex/inbox/<session>/`, and says where in its record
(`zminaInbox`). zmina writes one file per line there; the bridge starts a turn with the oldest once its thread is idle
and no request is open, echoes it in its console (`› …`) and marks it taken, which is when it counts as delivered.
Nothing is typed into the bridge's console, so the owner's input there never mixes with zmina's lines. Its lines carry the start's tag the same way
(its boot names it: Codex roles). A bridge of an
earlier zmina has no inbox: its role is typed into until it restarts.

### The batch window

A role with `batch: <duration>` on its entry (1m to 1h; default off, `off` too) gets its routine lines at most once a
window, so the lines that come while it works or rests start one turn of it, not one each. zmina keeps when it last
gave the role a line between turns, posted or typed (`batched_at` in its state); while the window has not passed since
then and every line in its queue is routine, the queue waits — for the beat, a command's delivery pass and the turn-end
hook alike. Once the window is over, the next beat gives what waits as one post (joined as above: at most 8 lines, the
doorbell for a big one), and the window starts again. A role never given a line since this zmina waits for nothing.
`zmina queue ls` says it under the role (`batched: routine lines only, they go together at 14:05 …`; `--json`:
`batch_until`).

Routine is every queued line but: the owner's own message from Chat, a line whose delivery card says the owner queued it
(`zmina send --when-idle` at his shell or from the cockpit), the role's boot line, the rename a start queued, a line only
its conversation may read (a slash command, the release and restart requests, the recovery pointer) and a task's handoff
packet. One of them anywhere in the queue lets the queue go as with no window, the routine lines before it first or
joined with it. The other holds (a failed turn, a plan's hold, a slash command's settling, an untold tag) come first.
`zmina send` without `--when-idle` is not held. A typed line whose Enter never sent it starts no window.

The dispatcher's entry takes the key too. Its post (above) waits for the window when it would start a turn — between
turns, or typed — and carries routine lines only: signals, other crews' lines, `FYI` lines, notices and the lines roles
queued for it with `zmina send --when-idle`. A signal of the owner's (source `hand`, `ui` or `owner`) or a queued line
that is not routine lets it go at once. A post into a turn it is in (`delivery_mid_turn`, the courier's pass included)
starts no turn: it goes as before and does not start the window again.

**The dispatcher's sleep.** `sleep_idle_minutes: <minutes>` on the dispatcher's entry (default off) lets it sleep: idle that long with nothing waiting,
no task, no draft, no terminal attached, the ticker puts it down (`dispatcher-sleep`), and starts it again (its resume
policy) once something waits past its batch window. `zmina ls`: `asleep, a line wakes it`; `send --if-up` still queues.

### The doorbell

The doorbell (`doorbell`, default true; `doorbell: off` turns all of it off at the next beat). What is about to be
delivered to a role, not the dispatcher, is sent as one short line when it is big, and the role reads the text with a
command: `[zmina] 3 lines wait for you (dev, ops on T-1, T-2): zmina lines show in-3fa9c1d2e4b5` (`1 line waits` for one;
who wrote them and what they are about come from the lines' delivery cards, three names and then `+N`, left out where not
known; the bell is under about 200 characters and carries no ack tail). Posted to the role's own channel (a Claude inbox
socket, a Codex bridge) it is the joined run, or the one line, over 1200 bytes; typed (`delivery: tmux`, a role with no
channel yet) it is more than one line that may be read together, or one line over 200 characters — and typed delivery then
takes the same run a joined post would, which is its one change. Below those sizes everything goes exactly as before. Never
a doorbell: the lines a post never joins (see Delivery: the agent's own channel), so a slash command, the rename, the owner's own message, the boot line, a
line only its conversation may read, a task's packet and a line already stored whole in the inbox; and never to the
dispatcher. The text is stored once in the crew's inbox as the numbered lines (or the one line) under an id made of the
role and the text, each line with its own `(zmina S-n)` tail, so each is acked by its own id; `zmina lines show <id>`
prints it (a bell rung before this name says `zmina inbox show`, its old name, and still reads as a bell). The bell is recorded as the post or the typed line it is, with a part for each line, so everything above holds
for the lines one by one: shown, never shown, ended, acked, given back, kept as failed (the failed record's text is the
bell's), and `zmina lines retry` puts the lines back at the head of the queue as separate lines (a new delivery may itself
be a bell). That a record is a bell is not a field of `state.json`: it is its text, and each line's delivery card says which
body it is in (`bell {body, shown}`). Seen: the conversation or the bridge shows the bell, never the line, so that is
`bell.shown` on the cards (log: `bell-shown`) and a part's card is `seen {by: fetch}` only when its body was fetched; a typed
bell that landed is shown, and its lines' cards close as `landed` as ever, with the fetch still noted on them. `zmina
lines show <id>` of a doorbell's text appends one line (`id`, time, who ran it) to `delivery/<role>.fetched.jsonl`, the role
being the one stored with the text, without the state lock and never failing the show; the next delivery pass or beat for that
role reads it and marks each line's card (log: `fetched`). It counts only when the role ran it: a fetch run by another role of
the crew, the dispatcher included, or by the owner's shell (`hand`) reads the lines for nobody, and one by a caller that does
not say who it is (an agent's tool with no `ZMINA_ROLE`, a shared Codex role's) is taken as the role's; a fetch older than
the bell's acceptance is an earlier bell's. A bell that failed as never shown and was fetched all the same has its failed
record closed (its lines were read; `zmina lines retry` has nothing to say twice). A bell that was shown is never rung again
by itself. After 10 minutes without a fetch each line's card gets `attention {why: bell shown, body not fetched}` and the
dispatcher gets one note for the bell — which role, how many lines, how long, and `zmina lines ls`, never the command that
prints them (log: `bell-unfetched`); the note is made only once the cards with that attention are on disk, so a role whose
cards cannot be written is told of nothing that pass (with its cards lost, an unfetched bell makes no note; the lines' acks and
the queue's records still stand). `zmina lines ls` lists the lines of a bell shown and not fetched under the role
(`bell     <words> (a bell shown 11-12 14:03, 12m ago, its text not fetched by dev)`); `zmina pending --role <role> --brief`
(the hook after a start or a trim) lists the bells shown and not fetched, each with its command; a line still waiting for its
ack is said again by the ack as ever, which closes the old card as `dropped` and may itself be a bell. A bell unfetched for 7
days is let go. When the lines of a bell go back to the queue (its conversation ended before it showed, `zmina lines retry`),
its stored text is replaced by one line saying they were queued again and will come with a new bell, and reading it is no
fetch; a bell typed where it may have reached the pane keeps its text readable until a retry gives the lines back. The text is
stored again, whole, each time the same lines are rung, which also keeps it. After a context clear no bell goes out until the
boot line the clear queued, which carries the sentence, has left the queue: what is ahead of it goes as it always went. Only a role whose current
start was told what a doorbell is is rung one: the boot line of every role but the dispatcher ends with one sentence about
it, and the start leaves `delivery/<role>.bell` (the time of the start) beside the role's cards; a role started by an older
zmina, one restarted by a zmina that does not write the mark, and a crew with `doorbell: off` get every line whole.

### Failed turns: how an API error is sorted and held

Network API errors (DNS resolution, connection reset or refusal, and similar connection failures) remain in `api-error` events and keep their retry hold, but send no dispatcher note. Other API failures still report as before.


The `StopFailure` hook's record (see Delivery) is sorted once, when it is written, by one pure function over the code and
the words, strictly, into three kinds. `transient`: any 5xx status or a `server_error`, `overloaded_error` or `api_error`
type whatever else is said, a gateway, proxy or HTML page, a status with no error type of its own, a 400
`invalid_request_error` (context length, content filtering, a message quoting `permission denied`), and whatever is not
recognised. `limit`: `rate_limit`, `rate_limit_error`, `usage limit`, `hit your limit`, `weekly limit`; its reset time is read
once and kept (`reset`, an RFC 3339 instant) from `resets 3pm (Europe/Berlin)`, `resets 3pm PST` (a zone in brackets or an
abbreviation right after the time, from one table: UTC, GMT, EST, EDT, CST, CDT, MST, MDT, PST, PDT, CET, CEST, and the IANA
names; any other zone is no time), `resets Oct 9, 10am`, `|<unix seconds>`, `try again in 2 hours` (whole units only: ms, s,
m, h, d, w). A clock time with no date that has passed today is tomorrow's, by the clock of its zone, only when that is within 6 hours of
the record (`resets 2am` recorded at 23:00 is a real reset 3 hours ahead; `resets 11:59am` at noon would be a day off); a date that
is none (Feb 31) and a time over a month off are no time. `account`: a pair that belongs together (401 with `authentication_error`; 402, `billing_error` or a credit balance too
low; 403 with `permission_error`; 404 with a `not_found_error` that names a model), or words that say it outright (an
invalid or expired API key or OAuth token, `please run /login`), or Claude Code's codes `billing_error`,
`authentication_failed`, `model_not_found`. Codex reports include `has reached its spend limit`, `You've reached your spend limit`,
`Quota exceeded. Check your plan`, `workspace is out of credits`, `hit your spend cap`,
`access token could not be refreshed` and `authentication session could not be refreshed`. A rejected request
quoting a workspace notice or a login error stays transient. Bare words (billing, forbidden, unauthorized)
and a status alone do not identify an account problem. The Codex bridge uses this classification for
the dispatcher's notice. Only a current Claude Code `StopFailure` record can hold a queue.

The queue of a held role waits a time, always: a transient error 5 minutes; an account error 30 minutes (a slow probe, not for
ever); a limit until its reset time, never under 5 minutes nor over 6 hours, and 5 minutes when the record has no reset. Then
one line goes, and a turn that fails the same way is a record of its own and holds the role again. The role's next turn
ending, or a restart (which removes the record), ends the hold sooner. The owner's own message (the cockpit's chat) goes
through any hold: while a role is held, the first of the owner's lines anywhere in its queue is typed, and is taken to the head,
out of its order, only at the moment it is typed; a line that was not typed (a draft in the input line, a typing that failed)
leaves the queue in its order. A failed typing is counted for that line itself, in `delivery/<role>.owner-tries` beside the
cards (not in state.json): it is spaced by the same 55 s and goes to the failed list after the same three tries as a head
line, the beat and the courier alike, and the first line's own failed tries are neither held against it nor touched. The queue's
order is untouched whenever no hold is on. A held role's full queue (20) takes the owner's message up to 5
past the bound. The courier looks again every few seconds while a hold lasts, and reads no record for a role
with nothing queued.

`zmina ls` adds the kind to the status: `… an API error, usage limit, resets Fri 15:00 UTC, queue held until 20:30 IST: <text>`
or `… an API error, account problem, needs the owner, queue held until 18:00 IST: <text>` (the end of the hold, here, in
the doctor line and in the event, is in the crew's timezone, else the machine's; a reset is in the zone its notice named); `--json` has `turn_error_kind`
(`limit`, `account`; none for a transient one), `turn_error_held_until` and, for a limit with a time, `turn_error_reset`. The
dispatcher is told once, in the line the ticker's step 9 describes: an account error as one that needs the owner, and, when
the role is held for it, for how long. A held dispatcher cannot read that note, and its signals (at most 20, past which a new
one is refused) and notes pile up behind it, so for it the owner is also told by a `dispatcher-held` event in the log, by `zmina
ls` and by `zmina doctor` (`holds`, with what waits behind it; listed only while the delivery would still hold, by the test ls uses).

### The crossing mark: a line that crossed a newer one

The crossing mark (`crossing`, default true; `crossing: off` turns it off at the next beat). Role A writes B a line about
a task; meanwhile B has written A a newer one that A had not been given when it wrote. When A's line reaches B it reads as an
answer to B's latest line, and it is not: the two crossed. So a line about to be delivered to B looks at B's own lines to A
on the same task (the cards in A's card file whose `from` is B and whose `task` is that task) and goes behind one of three
marks. `[written 14:02, before your last line on T-12 (14:05)] …`: B wrote its line after A wrote this one (a fact of time
alone, whatever became of B's line). `[written 14:02, before dev was handed your line of 13:50 on T-12] …` (dev is A): B's
newest line, written before, had not been handed to A when A wrote: it still waited in A's queue, had been given back, or had
failed before it was accepted. `[written 14:02, before dev had fetched your line of 13:50 on T-12] …`: it was handed to A in a
doorbell whose text A had not fetched (`zmina lines show`) by then. Only facts zmina knows with their own time decide the last
two: when the line was written, its card's `accepted.at` (posted, typed, put in the bridge's inbox), the doorbell's fetch
(`seen {by: fetch}` carries the time of the fetch itself), and its reader's ack. That the conversation showed the line is not
one of them, since it is noted up to a beat after the fact: a reply written seconds after B's line was handed to A is not
marked. B's lines that were dropped or given back (an ack said it again, aged out, `lines drop`, superseded) are not the line
asked after. Times are on the crew's clock (`timezone`), and a day is added to a time that is not today
(`Fri 23 Oct 14:05`). The task of a line is only what its sender said by structure, never read from its words:
`zmina send <role> --when-idle --task T-n <text>` (the task must exist, and what is kept is its id, so `--task 1` is `T-1`;
`--task` without `--when-idle` is an error, since a line sent now keeps no card when it has to be typed; the sender is the
role that ran the command, as for any queued line), and it is kept on the line's card. Never marked: a line with no task, or
none of B's lines to A on that task in A's cards (cards are kept 7 days, and only lines that went through zmina have one); a
line from zmina, the owner or no one (tool-generated lines, the owner's chat, a renotified copy, a task's packet or a
scheduled run, which are zmina's own); a line that is never read with others (a slash command, the rename, the boot, the
owner's own message, a task packet, a line only its conversation reads: the refusals of a joined post, above); a line to the
dispatcher, whose queue goes by its own post; and any line when A's card file is missing or does not read. That is the limit:
only a line queued through zmina, with a task zmina was told, can be marked. Lines sent between sessions with Claude Code's
own `SendMessage` never pass through zmina, so zmina never sees them and cannot mark them; to have a role's task lines marked
they have to go through `zmina send --when-idle --task`. The mark is made when the line is delivered, from the cards of that
time, and goes into the text that goes out and nowhere else: the queued line, its ids, its ack and its card's id stay the line
as written, so acks, give-back, retry, a renotified copy and the queue's records act on it as ever (a line given back is marked
anew when it goes again, and a renotified copy is a line from zmina on no task, so it carries none). A joined post carries
the mark after the line's number (`2. [written …] …`), and the record of the post (what `lines ls` and a failed record keep) is
the numbered lines without it; in a doorbell the mark is inside the stored text with its line, the text's id is made of the
lines as written (so a retry whose mark changed stores its text over the same entry), and the bell's short line says how many
crossed (`[zmina] 3 lines wait for you (dev, ops on T-1 · 1 crossed): zmina lines show in-3fa9c1d2e4b5`); typed, it is typed
before the line, and the record of the typed line (`sent`) keeps the line and, apart from it, the text that was typed
(`typed`, in `state.json`, state version 4), which is what the check that the input line took the line compares the screen
with: an owner's draft that merely starts like a mark is never taken for it. The size bound of a post and the thresholds of a
doorbell count the text with its marks. A post is found shown by its message's id, so a mark changes nothing there. The card of
the line says it was delivered with one: `crossed {with: <the id of B's line's card>, kind: newer | unhanded | unfetched,
at}`, shown by `zmina lines ls` as `crossed (newer)` on its facts line. The cards of A are only read, through the delivery's
own cache and under the same lock, and nothing is written or moved aside for them; a mark is the one thing a card changes in a
delivery. Every role that has a boot is told in one sentence at boot to say the task with `zmina send <role> --when-idle --task
T-n`; a crew with `crossing: off` leaves the sentence out.

### Acks: at least once

An ack record with no first delivery and no remaining queued, in-flight or failed line is discarded on the next beat: no reader ever received it. Delivered lines and lines still waiting to be retried retain their acks.

The lines of a role on its own channel wait for its ack: the dispatcher's signals (`zmina send dispatcher --when-idle --signal`, a closure's note, remote
lines — not health notes, not FYI lines (below), and not watch notes, which have their own `zmina watch ack`), lines queued with `zmina send
--when-idle`, and alarms. Each carries an id — `[zmina] S-12 dev: T-5 is on the branch · S-13 … (zmina S-12 S-13)`, or
`<line> (zmina S-14)` — given when the line is queued, so `zmina lines ls` and the recovery pack show it too — and the role's boot line says what to do: once handled (answered, a task recorded, routed, or
nothing to do), `zmina ack <ids>`. The line itself names no command: Claude Code tells a role that a message from
another session cannot ask it for a write, and a role was seen to refuse an ack the message asked for; told by its
own boot line, it acks. Until then a line
is said again `renotify` after it was last delivered, or after the role was last started fresh or trimmed by zmina
(its boot brief listed it then) (`S-12 (still pending since Mon 2 Nov 11:55) …`, the same id;
never while it is still queued or not yet seen; three times at most, then only listed; a line acked while it still
waits in the queue is taken out of it, never posted: a queued line is known by the S-ids zmina keeps with it, never
by its text), is listed in the dispatcher's
recovery pack (`unacked`) and by `zmina pending`, and is given back when the role's session starts, resumes, or has
its context compacted or cleared: a Claude role's settings from zmina carry a `SessionStart` hook (every source) that
runs `zmina pending --role <role> --brief`, whose output Claude Code puts into the conversation — the tag rule with
the start's tag, at every source (startup, resume, compact, clear: no boot line names the tag), only from the hook
(run by hand, with no hook input, it names none) and only when `--role` is `$ZMINA_ROLE`, the newest 20 unacked lines (`and K older ones: zmina pending`), and for the
dispatcher its watch keys that wait, and for any other role the doorbells it was shown and has not fetched, each with its command (`zmina lines show <id>`). Task packets
have their own acceptance (`task accept`) and carry no id. A role typed into (tmux, or started by an earlier zmina)
gets its lines as before, without ids.

### FYI lines: closed when seen

A line for the dispatcher has a class, given where zmina makes the line, never read from its text. Everything is a
line to act on (above) except three kinds zmina itself writes, which ask nothing of the dispatcher and are **info
lines**: a result's notice (`dev: T-1 result ready (worker-reported): …`), a release
(`released designer after 31m idle`) and a `keep: always` role started again
(`harvester: started again (keep: always)`). A line a role wrote (`zmina send dispatcher --when-idle --signal`, a closure's note), a line of another
crew, a watch's note and every other health note are never info lines.

- An info line is shown behind `FYI`, on the notices' line, last in the post:
  `[zmina] FYI dev: T-1 result ready (worker-reported): … · FYI released designer after 31m idle`. It has no S-id and
  no `(zmina S-n)` tail, so nothing says it again and neither `zmina pending`, the boot brief nor the recovery pack
  lists it (a result is still in the pack as an unread result). The dispatcher's boot line says: a line marked `FYI`
  needs no ack. `zmina ack` of an id that waits for nothing warns and changes nothing, as ever.
- It is closed when the dispatcher's conversation shows the post that carried it (`seen`): the log has `closed`
  (`seen: <line>`). A post that never showed goes back as it waited, the info line an info line.
- Info lines do not start a turn of their own at once: they wait up to 90 s for a line that goes anyway (a signal,
  another crew's line, the dispatcher's own queued line, a health note) and go with it, else alone. A release that
  parked nothing and a role started again wait up to 6 h for such a line: nothing follows from either, `zmina ls`
  shows both, and a turn to read one costs more than it is worth. They never go into a turn the dispatcher is in.
- A result's notice is made whatever the role wrote of the task itself: its own line naming the task is one to act
  on and need not be about the result, so both go.
- Typed delivery (`delivery: tmux`, or no inbox socket) shows no `seen`: an info line goes in the typed line behind
  `FYI`, after the signals, and is closed when the line lands (`closed`, `typed: <line>`); a typed line that never
  lands is kept as failed with everything in it (`zmina lines retry`).
- `info_lines: false` in the crew file turns all of it off at the next beat, no rebuild: each of these lines is a
  line as before — a result's notice a signal with an id that waits for its ack, nothing held back, nothing left
  out, no `FYI`, the boot line without the sentence. An info line that still waits then gets its id when it goes. A
  state written before the classes holds none: its lines wait for their acks as they did.

| Command | Does |
|---|---|
| `zmina ack <S-n>... \| --all [--role r]` | the lines are handled: not said again. An id that waits for no ack (acked already, dropped) or is another role's line is skipped with a warning on stderr, the rest are acked, exit 0; only the owner (no `$ZMINA_ROLE`) acks another role's ids, by id or `--all`. `--all`: every line of the calling role (`$ZMINA_ROLE`, or `--role`). |
| `zmina lines [--role r \| --all] [--full] [--json]` | a role's lines in one view: first the ones delivered and not acked (`unacked`, as `lines unacked` lists them), then what waits for it and what failed, as `lines ls` shows them for that role. Default the calling role's (a run by hand: every role's), `--role` another's, `--all` every role's; `--full` every line whole, the unacked ones too; `nothing waits` when there is none. `--json`: `{"unacked": [...], "queues": [...]}`, both lists as `lines unacked --json` and `lines ls --json` have them. |
| `zmina lines unacked [--role r \| --all] [--brief \| --capped] [--json]` | (once `zmina pending`; the old name runs it, and the session-start hook keeps saying `pending --brief`) the lines delivered and not acked: id, role, since when, how many repeats were scheduled. Default the calling role's. `--capped` shows only lines at the automatic repeat limit, also flagged by `doctor` even with empty queues. The last repeat may still be in flight. Inspect each with `zmina lines show S-n` and check for a task or answer before acting. A missing ack alone says nothing about the outcome. `--brief`: the block the hook gives the role at a session's start and after a trim (newest 20 lines; the tag rule at every session start, to the role itself only; the doorbells shown to the role and not fetched, each with its `zmina lines show` command), empty when nothing is to be told. |

Every tool's description sits in the context of every turn, used or not: a fresh session of a
setup with many skills and plugins fills ~50k tokens before the first word, and `Artifact` alone
~12k. `drop_tools` takes them out for the roles that never use them (tool names as
`--disallowedTools` takes them, `mcp__<server>` for a whole MCP server; never `ToolSearch` — without it every
deferred tool loads in full). A change applies at the role's next start; a role with
`resume: always` goes on with its conversation. A role whose `args` pass `--disallowedTools`
themselves keeps only that flag, with a warning: move the list to `drop_tools`, so the crew's and
the role's add up.

The skill list is the other part every request carries: each skill's name and description, sized by Claude Code
to 1% of the context window in characters (a server flag often raises it; descriptions are shortened when the list
is over it). `skills` trims it for the Claude roles: `listing` (characters, `9k`; passed as
`SLASH_COMMAND_TOOL_CHAR_BUDGET`) is the lever that saves — a listing of ~30k characters cut to 9k took ~7k tokens
off every request; `desc_max` cuts each description (`skillListingMaxDescChars`); `off` and `name_only` take
skills out or list them by name, `user_only` hides them from the model while the owner's `/name` still runs them
(`skillOverrides` `off`, `name-only`, `user-invocable-only`; exact names as the list shows them; no patterns).
Turning skills off saves only where the list is under its budget: at the budget the room freed goes to the other
descriptions.
A short description can make a role miss a skill: watch which skills a role calls before and after. A role's
`skills` go over the crew's field by field (a list it sets replaces the crew's; `off: []` clears it). A change
applies at the role's next start. A role whose `args` pass `--settings` gets the `listing` only, with a warning.
`listing` wins over a `SLASH_COMMAND_TOOL_CHAR_BUDGET` set in the environment the roles start from.

A tool result stays in the context and is paid again on every later turn. `output_cap` caps one result for the
Claude roles: `bash` is how many characters of a Bash output come inline (the setting `bashOutputMaxChars`; past it
Claude Code saves the output to a file and gives a preview and the path — a role reads a part of it then);
`read_tokens` is the most one Read returns (`CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS`; a bigger file is refused with a
hint to read a part), `mcp_tokens` one MCP tool result (`MAX_MCP_OUTPUT_TOKENS`). Numbers as `12k` or `12000`. Unlike
the read guard it covers every command and every file. A cap low for a role that reads build logs or long ssh output
costs it an extra turn per read: give that role its own (`output_cap: {bash: 40k}`) or `off`. A role's `output_cap`
goes over the crew's field by field; a change applies at the role's next start. A role whose `args` pass
`--settings` does not get `bash`, with a warning. Codex roles take none.


### Screen rules: what zmina reads on a screen

Where Claude Code's session file and the hooks do not say, zmina reads a role's screen (the text tmux captures): a usage-limit
notice, the last words a role said (`now`), the folder-trust and exit questions, a dialog's choices and footer, the footer
`peek` cuts. Every marker is a row of a table embedded in the binary, one file per engine
(`internal/screenrules/rules/claude.yaml`, `codex.yaml`, `antigravity.yaml`): `id`; `engine`; `sets`, the flag a reader looks for
(`usage_limit`, `say_mark`, `tool_call`, `trust_option`, `exit_dialog`, `dialog_option`, `dialog_footer`, `footer_hint`, …);
`means`, in words; `match`, one of `regexp`, `contains` or `prefix` with `trim`, `lower` and `skip_prefix`; `region`
(`last_lines: N`, the rows from the bottom the reader captures, or `input_box`; none: the rows it was given); `scope` (`line`,
the default, or `text`); `priority` (higher is tried first); `since` / `until`, free text for the CLI releases the row holds
for; `note`, free text of the crew's own (1024 bytes at most). A row of `kind: builtin` only names logic that stays in Go (the input line's colours, a dialog's geometry, the walk
that cuts peek's footer); it is listed so that each way of reading a screen has an id, and cannot be overridden.

When a CLI release words something differently, the crew mends it without a new zmina: `screen-rules.yaml` next to the crew
file lists rows under `rules:` by id. A new id adds a row, an embedded id replaces it (a whole row), `disabled: true` takes it
away.

```yaml
rules:
  - id: acme.limit.wording          # added
    engine: claude
    sets: usage_limit
    means: a newer wording of the notice
    match: {contains: "plan exhausted"}
    region: {last_lines: 12}
  - id: claude.peek.hint-todos      # taken away
    disabled: true
```

Rows are bounded, because the file is read over every pane at every beat: a regexp or a literal is at most 512 bytes, a regexp
of the file compiles to at most 250 instructions once its repeats are unrolled (`(?:a?){200}` is refused) and all its regexps
together to at most 1000, a file lists at most 64 rows, a row reads only the first 512 characters of each line, `last_lines` is at most 80 (the capture the ticker and `zmina peek --why` both take), an id is letters, digits, `.`, `-` and `_`,
starting with a letter or digit (64 at most). Which fields apply to which flags: `match`, `trim`, `lower`, `skip_prefix` and `priority` to every flag but `say_tail` and `chat_dialog_frame`, which are removed where they match: their `match` is a `regexp` alone; `scope`
is the flag's own (`text` for `trust_question` and `exit_dialog`, `line` for the rest) and may be left out; `region.last_lines`
only to `usage_limit`, `trust_question` and `exit_dialog`; `region.input_box` only to `usage_limit`; a row of the codex or antigravity table
only sets `usage_limit` (every other flag is read for Claude screens). A row that names what its flag ignores is refused at load,
with its id, like a bad regexp.

What an override can change is the words zmina reads: a usage-limit wording (`usage_limit`), the markers of the role's last words
(`say_mark`, `tool_call`, `say_cont`, `say_stop`, `tool_body` — the `⎿  $ …` row of a running shell command, whose head above it
is no words — and `say_tail`, a mark after the words that is not part of them, the ` · summary` of a line written on a
reminder), peek's footer (`footer_hint`, `footer_option`, `footer_model`, `footer_path`).
It cannot change what zmina presses or types, and the words a row picks out are quoted where they reach a note or a status (one line, cut, control characters stripped, a session tag shown as `[zmina:…]`). A limit notice is told once for as long as it stays on the screen, whatever its words do meanwhile, and again only when the time it resets at is another one or it has gone and comes back. A row of the file for `usage_limit`, `say_mark`, `say_cont` or `say_stop` never matches the input line (a row that starts with `❯`, where the owner's own words are), whatever its pattern says. The rows that decide a key — the exit question's answer (`exit_dialog`), the trust
question's (`trust_*`) — or the dialog a key is pressed into (`dialog_*`, `chat_dialog_*`) are protected: a file that adds,
replaces or disables one is refused whole, naming its id. The input line, which gates every line typed into a role, is a
builtin and cannot be touched. And whatever a row captures, the exit answer is one digit, and the trust answer only moves the
cursor (Down or Up, a few times) to the yes answer and presses Enter.

It is read by every command and every beat of the ticker, and only when it is a plain file (or a link to one) of at most 64 KiB.
A file that does not read (a field it does not know, a bad regexp, a builtin or an unknown id disabled, a row of `kind: builtin`,
an id twice, a `sets` zmina never reads, a second YAML document, an anchor, alias or `<<` merge key, a symlink that points at
nothing) is ignored whole: the embedded rules stay in force and nothing stops. A command says so once on its stderr (`zmina: warning: … screen-rules.yaml is ignored …`; not a command a role's hooks run), the log has one `screen-rules-refused` event for each reason a day (`screen-rules.told` beside the crew file keeps the hash and time of each, so the log is not read for it), and `zmina doctor` says so in its `screens` line (a warning naming the row); the reason is printed as one line of printable characters, cut at 300, and for a good file
`overrides in effect: N rules from …: added a, b; replaced c; disabled d` (at most twelve ids named, then `and N more`). `zmina peek <role> --why` names the row and the screen
line behind a fact read from the screen.

