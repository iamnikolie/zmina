# zmina — agent reference

zmina runs role sessions — a designer, a reviewer, developer seats, whatever the crew file names —
as long-lived Claude Code sessions, one tmux session each on zmina's own tmux server
(`tmux -L zmina`). One role is the **dispatcher** (`zm-dispatcher` by default): it never sleeps,
routes tasks to roles, starts and stops them, and hears the ticker's health notes. The work
itself lives in a **task ledger** outside any session, and everything that happens goes to an
**event log**.

**This reference in parts**: `zmina skill` prints this introduction, the list of topics and the dispatcher's part;
`zmina skill <topic>` one section (`zmina skill tasks todo` several; a word of a name finds it: `task` is Tasks);
`zmina skill all` all of it, over 800k characters, which no single tool result holds (they are cut near 30k): pipe
it (`zmina skill all | grep -n <word>`). A section too long for one result prints its start and names its parts.

`zmina` and `zmina --help` list the owner's commands only (ls, attach, peek, send, todo, later, remind, show, log, doc,
ui, usage, limits, up, down); `zmina help all` lists every command, grouped by who types them: the owner, the
dispatcher, plumbing (roles, hooks and the ticker), setup; `zmina help <command>` is that command's help. `--config`
and `completion` are left out of both lists and work as before. A command that only groups others (`task`, `later`,
`node`, ...) prints its help alone or with `help` after it; a word after it that is none of its commands fails, exit 1,
with the commands meant (`zmina later lss`).

**A name first runs the command in that crew**: `zmina <org> [<crew>] <command> ...` is `zmina --config <crew>
<command> ...` (`zmina acme office todo` = `zmina --config acme-office todo`; the default crew goes as `--crew
~/.zmina/crew.yaml`). An organization is one the owner signed and this node holds; a crew under `~/.zmina` that none
lists is an organization of one (`zmina ops ls`); the crew named as its organization is its main crew (`zmina acme
ls`), another member is named by its short, its name minus `<org>-`, or its whole name, after the organization's
(`zmina acme-office ls` is refused, naming `zmina acme office ls`). A command name beats a name, an organization beats
a lone crew of its name, the organization's own words (`tasks`, `files`, `asks`) beat a crew short and a role of the main
crew of that word (doctor's `names` line says so), a crew short beats a role of the main crew; a first word that names
nothing still gets the commands meant (`zmina lss`), the new ones of old names too (`zmina tock`: `sys lock`, `sys tick`). A command for a crew of the organization not on this node is
refused, and so is `default` while both `~/.zmina/crew.yaml` and `~/.zmina/default/crew.yaml` are there. **The main
crew's call word**: with `call: acme` in `~/.zmina/crew.yaml`, `acme` names that crew as `~/.zmina/acme/` would (`zmina
acme ls` is `zmina --crew ~/.zmina/crew.yaml ls`, `zmina acme` its glance), the help's names line shows `acme` in place
of `default`, and `default` keeps working, unlisted. It is typing on this node only: mesh addresses, `node ls`, the ui
page's crew key, events and placement keep `default`. A `~/.zmina/acme/` beside it makes `acme` name two crews, refused
as above; a call word that is a command is the command's. Doctor warns of both, and says in one `names` line which crews
of that name other nodes run (`acme here is the main crew; node1's is node1/acme`).
**A name with no command attaches** where the crew places the role: `zmina <org> [<crew>] [<role>]` is `zmina
--config <crew> attach <role>`, the crew's dispatcher when no role is named (`zmina acme office`); a role the crew file
places on another node (Placement), and any role of a member crew that is not on this node but on the one node its
organization binds it to, is `zmina attach <node>/<crew> <role>` (over that node's address, `ssh -t`; with no role
named, the dispatcher the crew file here names, or `--dispatcher` for a crew with no file here, so that node's crew
file says which role is its dispatcher); a crew bound to more nodes than one is refused, naming them, and so is one
bound to none; `zmina <org> [<crew>] <role> attach` is the same line. **A role, then a command** runs it for
that role: a command that takes the role as its first argument gets it there (attach, peek, send, keys, restart, up,
down, explain, choose, sleep, task new: `zmina acme office alex peek` = `zmina --config acme-office peek alex`), one
that takes `--role` gets `--role <role>` at the end, before a `--` (log, usage, lines: `zmina acme office alex log` = `zmina
--config acme-office log --role alex`); any other command is refused with the line to type (`todo takes no role: zmina
acme office todo`), and so is a flag between the role and its command (it would run the command without the role);
a crew not on this node runs nothing. `zmina <org> tasks|files|asks` are the organization's lists (below). `zmina --help`
begins with the names this node has,
and `zmina doctor` warns of each word read otherwise than it looks (`names`).

**A name alone is the organization at a glance**: `zmina <org>` is `zmina org overview <org>` (a lone crew too, as an
organization of one): a row per member crew and node the declaration binds it to (a crew bound to none, here), with its
short, the node, its roles up there and its open asks there (decisions and checks); then the five newest files of the
shared space, each with its age and the crew/role that changed it, read from the log of the copy on this node (by age;
nothing marks a file seen). A crew's task export is one more line, not one of the five: `<crew>/tasks/` with how many
cards it holds, at the age of the newest card it still holds (a card removed since does not date it). A crew's row for
this node reads its file here; a row for another node asks that node over the owner's command line to it (`zmina ls <node>/<crew>`'s path: its `ls --json` and `todo ls
--json`), all such nodes at once; what a node answers is data, printed without control characters and never run. A row
not read (its node does not answer, its zmina does not know the verb or flag, no node to ask) is a `not read` row and a
line under the table saying why (`<crew> on <node>` when the crew has several rows); a crew whose asks did not all read
(an ask's file here that does not load, a far list that says `complete: false`) shows its count as `2+?` and a line
saying why; the page still prints and exits 0.

**The organization's lists**: `zmina <org> tasks|asks|files` is `zmina org tasks|asks|files <org>`, one table of the
rows of every member crew, each crew read on every node the overview has a row for it, the crew's short and the node in
the first two columns (a far node asked over `task ls --json` and `todo ls --json` there, all such nodes at once).
`tasks`: the active tasks (id, role, state, age, headline). `asks`: the open asks, decisions and checks, the ones the
overview counts (`decision!` is a decide). `files`: the shared space's files as the log has them, newest first, each
with the crew and role that changed it last and its age, no node column; a node with a member crew reads its own copy,
one with none reads the first member crew on another node that answers (`space log --limit 0 --json` there), and the
overview's newest shared files are read the same way; a lone crew has no shared space and is refused. A row not read (its node does not answer, its zmina does not know the verb or
flag) is a line under the table, `lab not read: beta: …` (`<crew> on <node>` when the crew has several rows); one not
read whole (`tasks` or `asks` it could not load) is `lab not all read: …`; the list still prints and exits 0. A far
crew's task files that do not load are not said: `task ls --json` there lists only the ones that do. Far text
is data, printed as one line without control characters.

**Old names keep working**: a command that moved keeps its old name as a hidden alias that runs the new command with
the same arguments, so its output, `--json` and exit code are the new command's. It says `zmina <old> is now zmina
<new>` on stderr at most once a day per crew and name, never on a hook's or the ticker's run. zmina itself asks a far
node with old words (`connect`, `space log`) so that an older zmina there answers too, and drops a newer one's notice
from what that node wrote on stderr.

**Output is compact by default**: one line per item, only what an agent needs to act — every output read stays
in the reader's context for every turn after it. Ask for detail only when the compact view does not answer:
`--all` (every item, closed ones too), `--wide` (every column), `--full` (whole texts), `--json` (for machines).
`zmina ls <role>` and `zmina task show <id>` look at one thing. Notifications carry the gist and the command that
shows the rest.

**Any id in words**: `zmina show <id>...` reads every family zmina prints — `T-` task, `A-` question or check for the
owner, `L-` parked item, `S-` a line waiting for (or given) its ack, `R-` reminder or alarm, `LS-` lesson; any case,
the dash optional (`t14`, `ls-2`); several at once — as a head line (the id and its title or text), where it stands
(who has it, state, age; a task or parked item also the chain it belongs to, `L-3 → T-9 (this)`) and `act:`, the one
command to act on it. An id it does not find is said so, never an error; a word that is no id names the families.
When you name an id to the owner, name what it is too.

