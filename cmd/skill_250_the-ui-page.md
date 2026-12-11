## The ui page

`zmina ui [--addr 127.0.0.1:7517] [--no-open]` serves one live cockpit for **every crew of the mesh**: every crew
under `~/.zmina` (`crew.yaml` and each `<name>/crew.yaml`, looked up again on every refresh, so a new crew shows
without a restart) and, on the owner's node (the one with `owner.key`), every crew of every peer in `zmina node ls`.
A machine without peers is a mesh of one. It opens the page in the browser.
`zmina ui --dev <dir>` is for work on the page itself: it serves the page's files from `<dir>` (`internal/ui/static`
of a checkout) as they are on disk, listens on 127.0.0.1:7518 unless `--addr` says otherwise, leaves the running
cockpit alone, and puts a small script into each page that swaps a changed style sheet in place and reloads the page
when a script or page it uses changes. `make ui-dev` runs it and rebuilds zmina on a Go change; the page reloads once
the server is back.

The board page itself is React and TypeScript under `web/`, built into `internal/ui/static` by `make ui-build` and
committed with the change (go build needs no Node; a test fails when `web/` changed and was not built). `zmina ui --vite
http://127.0.0.1:5173` takes that page from the Vite dev server `make ui-vite` starts, so a saved change shows in the
open page at once, without a reload, and the session stays attached; every other page and the api are zmina's own.
Only a loopback address is taken, no cookie goes to Vite, and while Vite is not running the built page is served.

- **Now** is what a wide screen opens on, every time (the phone keeps its tabs; a look into Everything lasts for that visit and is not kept): one sentence names what will wait least, up to
  four cards under it are answered in place (the recommended answer on a button, another answer or a talk with the
  role beside it, all shown from the start), the rest is folded, and each organization stands beside them with one word of its state. The order:
  what runs out within two days, a role stopped at a question on its screen (its choices on the card's buttons,
  whether or not anything is on the owner's list), a role that is down and holds work, a question that stops a role, a task the owner
  holds, what runs out this week. A deadline is the item's `due`, else a date with a time its own words name, taken
  when it falls between a day ago and a week ahead; checks with a deadline stand as one card. «Everything» is the
  full cockpit. A choice pressed on a role's question that has meanwhile left its screen says so (the role was
  answered there or went on) and the card goes; a role's question names the role's own crew.
- **Peers** are read in the background over the mesh (`crew/status`, owner-signed and read-only: roles, tasks,
  asks, alarms, every 20 s; spend every 3 min) and cached, so a slow or down peer never holds the page. Each node
  shows when it was last seen: `fresh`, `stale` (no good read for 2 min: its last read stays on the page, marked) or
  `offline` (never read; the error in its tooltip). Off the owner's node peers are listed, not read. Update zmina on
  every peer: an older one answers `update zmina on this node`.
- **One view**: «All» merges every node's crews; every item, a question too, is labelled `node/crew` once there is more
  than one node (a crew's key on a peer is `<node>/<crew>`; the label is dropped once the switch narrows to that node or
  crew); the switch filters by node or by crew. A peer's items are answered in place like this node's: the answer,
  Done, Later, a reminder set or moved, goes to the item's own node as an owner-signed mesh write (`todo/act`,
  `alarm/act`, through relays like a terminal; the owner signs the node it is for, and only that node does it), which
  does it as its own page would — to that crew's dispatcher — and
  says what it did. A node older than this one answers `update zmina on this node`, and the row says so.
- **The switch** is nodes: «All», then each node with its health dot; a node with more than one crew reads «box-ops 3 crews
  ▾» and opens a menu of its crews (spare and silent words, then its stopped line); a crew chosen shows as «/ acme ✕».
  The newest event in the header is one clause cut at a word to 80 characters, whole in its tooltip; a click opens
  History. A filter with nothing in your move says so and links back to All with what waits elsewhere.
- **A question on a session's screen** (a dialog with numbered choices) stands first in your move: the row says the
  question, and opened offers each choice as a button (`chat/action choose`, on the node the session runs on); choices
  that ask for words (Type something, Type something else, Chat about this) are left to Talk and its Terminal. `zmina ls --json` carries
  it as `dialog: {question, options (n, label, detail), cursor, id, tool, subject, multi}` (a permission prompt whose call its hook
  recorded within 1 s of the wait's start shows the `tool` and the `subject` — the command or path — and its id covers them; the
  cockpit shows the subject under the question; `multi`: several choices can be ticked). A role started with the `PermissionRequest` hook
  has the words of its question from the hook, whole (see the hook paragraph under Delivery), the screen's otherwise.
- **Talk**: every session card, and the holder line of an opened task, has «Talk»: the role's conversation (Chat) opens
  in a panel beside the cockpit, which stays in view and keeps updating behind it; on a phone the panel is the whole
  screen. Any role of any node: a peer's over the mesh as Chat reads it. «Open page» opens it as its own page; Esc
  closes it. Only Chat and Terminals may be framed, and only by the cockpit itself (`frame-ancestors 'self'` on `/chat.html` and `/terminals.html`, `'none'` on every other page). A card's «Talk to <role>» there (ids as cards,
  under Browser chat) switches the panel, or the Talk tab, to that role.
- **Red means act now**: a live crew's ticker overdue, a peer node offline, a role down that holds an active task
  (not one asleep). Nothing else is red. A `spare: true` crew shows the quiet word «spare» and is never red; a crew
  retired into another (`zmina crew retire --moved-to`) leaves the page, the switch and every count; one retired with no
  successor sits in the stopped line as «retired».
- **Stopped crews**: a crew stopped on purpose (`zmina down --shift`) with nothing waiting on the owner leaves «All»: one
  muted line names them, a tap shows one. A crew whose ticker has been silent for an hour without a stop stays,
  its chip marked `ticker stopped 1h`; a stopped crew that still holds something waiting on the owner stays too.
- **One cockpit per machine**: a running `zmina ui` records itself in `~/.zmina/ui.json` (0600: its address, pid and
  a handoff secret). A second plain `zmina ui` asks it for a one-time login code (one use, one minute) and opens
  `…/?login=<code>`, which signs the browser in and leaves the address bar; the token is never put in a URL, a
  shell's history or a process's arguments. With `--addr` it binds that address as before; when a cockpit already
  answers there, it opens that one signed in the same way: the handoff secret goes only to the cockpit `ui.json`
  records at that very address, any other is asked with `--token` (or `$ZMINA_UI_TOKEN`), sent as a Bearer header,
  never in an address or a cookie. These calls follow no redirect: a 3xx there is not a cockpit, and neither the
  secret nor the token reaches the address it names. An older `zmina ui` there, without login codes, opens unsigned: a browser not signed
  in uses `?token=` once.

One screen, top to bottom by what a delay costs:

- one sentence on top: «you hold N · answer N · going N · parked N» (red once anyone has waited on you an hour), a
  crew switch, and a ticker that stopped in any crew;
- **you hold** — what stands until the owner answers: tasks `waiting` on the owner and asks with `--blocks`, the
  longest first, each with its latest `--note` (what the owner is to do; the why without one); a tap on the row
  opens the why, the note, the link, who waits, the reply and Done (it says «done» to the session that waits);
- **answer** — the other asks, one row each (title, age, the recommendation as a chip that takes it), six then
  «more»; checks as one line «by hand: …», each opening its row;
- **going** — open tasks, and tasks waiting on a role of the crew (`--on <role>`, or answered and back with the
  dispatcher): the role, the title, the latest `--note`, how long, whom it waits on;
- **parked** — the whole later list (Bring back: a note to the dispatcher; Discard: `later drop`), older than a week
  marked;
- **waiting on others** — tasks waiting `--on` a person, one line per person, open on click; a row opens like a
  going one, with Take it back (`task set <id> waiting --on -`: it waits on the owner again);
- **alarms** — every alarm still to ring, soonest first: the time (the day too when it is not today), what it is
  (`<role> wakes` for a sleeping role, `back: <text>` for a parked item), whom it is for. A row opens to a field for
  the new time (`tomorrow 09:00`, `+2h`) with Move, and Off (5 s undo). «Set» on the heading opens a reminder for you:
  what, when, Set — for the crew the switch shows, else the default crew. An alarm for a parked item dealt with
  meanwhile is not shown;
- a bottom line with how many tasks were done today and «history», the event log in words, in a drawer.

Below 1400 px that is one centred column. From 860 px an empty «you hold», «answer» or «going» is not drawn: one
muted line names the empty ones in their place; empty «parked» and «waiting on others» are not drawn at any width.

A page left open picks up a new zmina by itself: once the stream says another build serves it, the page loads again
the next time it goes out of sight or comes back (a draft's text and files are kept), never while it is in use.

Below 861 px (a phone, the home-screen app) the page is three tabs at the bottom — **Agents · Talk · Later** — under a
52 px head with the tab's name and the beat; the phone has no crew switch: it shows every crew, and every row says
where it is. **Agents** opens with three numerals — waiting on you, working, idle — each a way to the first crew that
has them (idle to its idle line, opened), then one block per crew (D-19; the crew's name is the key: `ops` on this machine and on a peer is one block):
its head names the crew, its machines and how its roles stand («1 down · 1 waiting · 2 working · 4 idle»), and the blocks
come in that order — a crew with a role down, one waiting on you, one working, then idle-only, ties by name. Inside, one
row per role, never per item: the ones waiting on you (a role down that holds a task and a crew whose ticker stopped
first, in red; then a question on a session's screen; then by the oldest item — its title, its age, how many on the
role's glyph from two), then the busy ones with their task; a row names its machine only when the crew lives on more
than one. The idle roles fold into one line («4 idle · devops, dispatcher, …») that opens them in place; a crew with
only idle roles is its head alone. «Yours by hand» and «Alarms» close the tab as one line each. A tap on a row is Talk
with that role, and Talk keeps it (also across a reload); on the phone Talk's head is a title only — the role and «crew
· machine · state» — so the conversation is chosen on Agents. The Agents tab's badge counts the roles that
wait on you, red while one is down. **Later** is link rows — Parked, Alarms, Yours by hand, Done today, History, Crews
and nodes; an item of the first three opens as a bottom sheet: what it is, who raised it, where, its text, one action
(Bring back, Move to… with +2h / Tonight 20:00 / Tomorrow 09:00 / Mon 09:00 chips, Done) and «Talk to <role>».

From 1400 px the page is a cockpit on one screen, without page scroll: the header carries the z mark, which redraws
on every tick (faded while the page has lost the stream, red while a shift is stopped or its ticker silent), and the
newest event; seven
readouts (you hold, answer, working roles, waiting on others, parked, done today, and spent today — API-equivalent
dollars as `zmina usage` counts them, the week under it; a zero goes dark); then two
zones. Left, **your move** (what you hold, then the asks and checks, each with its recommendation as the chip; a
returned parked item tagged «back»; then the alarms, as above).
Right, with more than one crew, the **map** (the switch «map / sessions and tasks» in its head; the browser keeps
the choice): one lane per organization — the one a crew's file names (`org`), else the crew's own name, so the same
crew on two machines is one — with what it wants from you (how many, and the oldest in words; a role down first, in
red), how its roles stand (down, waiting, working, idle), who works on what (a click is Talk with that role) with a
dot per role on each machine it lives on, and the people it waits on. An organization's name opens it: the whole page
then shows only that organization (your move and the readouts with it), and the map draws its crews, a column per
machine, each role where it runs — down, waiting or working as a card with what it is on (a held task by its title)
and its folder, the idle ones as small chips; «All organizations» goes back. Every crew shown is on the map, also one with no role up. A seat a crew names on two machines is one role, standing as the copy that runs says; two copies that both run are two.
«Sessions and tasks» puts back the **sessions**: one band of equal cards across the crews (its line: how many are up and not started,
each crew's last tick; per session that is up: its role's glyph as its lamp (faint while idle, teal and breathing while
it works, amber when it needs you), its role, its crew while every crew shows, its state and since when with what its role spent today (API-equivalent, once it is a cent), its context
as a ring once it fills 75 % of its `context_max`, where it compacts (amber, red from 90 %; below that the numbers
are in the card's tooltip), and what it says it does; a working one is lit, the idle ones lie as one stack after the rest, the last to go idle
on top, until «+N idle» or «spread» lays them out; with more than one crew shown the cards stand under a head line per
crew — the crews with a working role first, each with its idle cards in a stack of their own; a crew with none is its
head line alone, «N idle ›» laying its cards out), and under them the **task board**:
every active task in four columns — in progress, waiting on you, waiting on others (a stack
per person under their name, how many and the oldest; the oldest card on top; one person spread at a time), and parked (each opens to Bring back and Discard;
«history» in its header) — as cards: the project's dot, the id and the age; the title in two lines; the latest note
in one (waiting on you: what it needs from you); who has it. Any other column of two or more folds into a stack (its header's
«stack»; «spread» or «+N more» lays it out again; the browser keeps the choice): the top card, the edges of the rest.
An empty column folds to a strip, and each column scrolls on its own. A card's corner opens its task on the whole
screen (Esc closes): the latest note, what was asked, its timeline from the event log, the card's actions, its details
(holder and its state, project, its cost line as `task show` prints it, dates, repo, branch, worktree, link) and the holder's screen as `zmina peek` shows it. Every row opens in place
as above: one primary with an icon and its word, the other actions quiet, each a small icon and its word; when a
narrow line cannot hold them, the buttons move under the field together, and the quiet ones under the primary
together. An opened board card puts every button on one small line under the field; in a narrow column the quiet ones
keep only their icon, the word in the tooltip. Amber marks only what waits on
you; a project is a dot before the title. While a reply is typed the page holds still and catches up after.
A role that stands at a question on its screen (a question with choices, or a permission dialog), on this node or a
peer's, marks the card of what it is on: its task, the work that holds that task, or, with nothing, a card of the role
itself. The card stands at work, never queued (a task the owner holds keeps its place), first in its column, with an
amber border that glows (still under reduced motion) and the line «<role> asks you: <question>». Opened, the card
shows the question on top: every part of it whole, each choice a button, the recommended first; one press answers a
one-part question, several parts send together. The press goes to that role's screen as Chat's own answer does; a
press that does not land says why.

Rows carry no buttons: a tap opens the row in place (its «›» is the row's own button, named by its title, for the
keyboard and assistive tech; the actions it opens sit beside it, never inside it), one at a time, Esc closes it — the title
wraps, then the latest note, one faint line (who waits, the link named by its source; ids in the row's tooltip),
and one action line: the reply field where the row takes words, one primary (the recommendation, Done, Bring back,
Take it back; Send once words are typed), the rest muted (Later, No, Hide, Discard); from 860 px hovering a row
shows its actions in place. Every
answer goes, after a 5 s undo, to that item's crew's dispatcher only. Every project gets one of five tints (by
its name, or `projects: <name>: tint: pN` in the crew file), a rule at the row's left; hovering a row raises its
project across the page. The page's words are English only; task notes and todo text show as they were written.
Todo answers never type into a role. The separate Terminals page attaches directly to an existing role.

**Sessions up, down, restart.** `POST /api/seat {crew, role, action: up|down|restart, as?}` (the buttons on a People head, below) does what `zmina up <role> [--as N]`, `zmina down <role>` and `zmina restart <role>` do, in the cockpit's own process, as `ui`, and answers `{line, seat}` (`seat`: `dev` or `dev#2`). A copy is named `dev#2` or by `as` (2 to 9). `up` with no copy named on a role with `instances:` starts the next free seat: the lowest copy that is down, the role itself being copy 1. The state's roles carry `instances` (1 without the key), `next_copy` (that seat, empty when none can start) and `can_up` (why, in a sentence) on the role's own row, not its copies'; the board's `seats` carry them too. Refused with a plain reason, 409: every copy up, or the role up with no `instances:`; `down` of a seat that is not up, or of the dispatcher (it stays up: `zmina down --shift`). 404: no such crew or role. 501, «not on this machine yet»: another node's crew (`<node>/<crew>`).

The buttons sit on a People head, in a row under the state line and left-aligned with the name: an agent at work or idle shows «Restart», «Stop» and «Workspace» (open the role in the Workspace); an agent that is off shows «Start» (`up` for that seat) instead of the first two; a family head, or a role with `instances` above 1, adds «+ <next_copy>» (disabled, its title the role's `can_up`, when `next_copy` is empty; a role with one copy that is down offers «+ <role>»). Grid tiles have no buttons. Stop and Restart wait 5 s: the line reads «Stopping in 5 s» or «Restarting in 5 s» and the button turns into «Undo»; the request is sent only when the 5 s run out. Below 861 px the text buttons fold into one «⋯» menu. A crew on another node shows the buttons disabled («Not on this machine yet»).

**The dispatcher's page.** A crew's dispatcher opens in People as its own page (D-26): its day (each step with the order or the model that took it, and what the model's runs cost) beside the rules it works by: where work goes (the routes, a row each), the standing orders (each with how often it fired this week), the owner's notes, the limits used of allowed. Read-only: a rule changes by the owner's word to the session, which edits the crew file. `GET /api/dispatch` answers one object a local crew. The rules' texts (each order's `says` and `why`, the `notes`, each route's `what`) come in the owner's language once they are said: a small model says them once for each version of the crew file (its sum, with the texts as zmina words them, so a zmina that words one differently says it again) and each language (the cockpit's, else the crew's `owner_lang`), kept in `plain/dispatch-<lang>.json` of the crew's state and counted in the plain text's daily spend and cap (Plain text). The look that finds none starts the run in the background and answers in English at once; the page asks again every 30 s. When they are ready `lang` is set, the texts are in that language, and the crew file's English is beside each: `said` (an order's `says`), `why_said`, `what_said`, and `notes_said` (parallel to `notes`, empty where a note was not said); the page shows the English as the text's tooltip. An order's id (the chip), the seats and the names the file uses stay as written, and a `says` keeps its arrow (`when → do`), which the page splits it by. A text that lost its arrow, or came back empty, is asked for once more (that try holds only the texts still missing); the texts that passed in either try are kept and the others stay English, and when none passes, or a run that cost money gave no answer, the version is kept as failed and not tried again until the crew file (or zmina's wording) changes. A run that gave no answer and cost nothing is tried again after 10 minutes. In English nothing is run or spent and the page shows the crew file's words. At a cap of 0 or a spent cap no run is started and nothing is spent, but a translation already kept for this version of the file is still shown; with none the page shows English.

**Workspace.** The page's tab after Board, Todo and People, `#view=workspace`: two panes side by side (or stacked, the ⇆/⇅ switch in the corner), each a strip of tabs over one body. A tab is a role as Chat (the Talk panel's `chat.html`) or as Terminal (`terminals.html`), each an iframe that is made when its tab is first shown and kept alive while the tab is open. «+» opens a picker (filter; Enter = Terminal, ⌘Enter = Chat; roles ordered you, work, idle); «Workspace» on a People head, and «Talk to <role>» from a chat, open that role as a tab. Tabs drag within a strip, between strips, or onto the right or lower half of the only pane to split it; the divider drags (min 320 px a pane) and a double click makes it 50/50. A tab is as wide as its content, up to 240 px: the role's name, the crew after it in faint type when two crews have that role (cut first), and a chat or terminal glyph. It shows a dot and a 1 px ring when its role waits for you (`you`), a faint dot when its state changed while the tab was out of sight, and its face dimmed when the role is stopped. Closing a tab never stops the session. The layout is the browser's own: `localStorage` `zmina.workspace.v1` (`{orient, ratio, panes: [{tabs: [{seat, kind}], active}], focus}`), and `zmina.workspace.v1.narrow` below 861 px, where there is one pane, no divider and no switch. The seat is the board's seat key (`<crew key>/<role>`; a peer's crew key is `<node>/<crew>`).

**Terminal embed.** `terminals.html?embed=1&node=<node>&crew=<crew>&target=<role>` is the Terminal tab's body: no page header, the footer toolbar kept, the cockpit's colours (copied from the parent frame; the terminal's ANSI green, red, yellow, blue and cyan are the tokens work, bad, you, muted), and it attaches to `target` as soon as that role is up with no Connect press; a dropped connection is remade after a growing pause, and a role that is not up is looked for again every few seconds. Without `embed=1` the page behaves as before (`?view=terminal` needed). `chat.html?embed=1&surface=bg` is the same for Chat: the cockpit's flat background.

Bound to 127.0.0.1 by default and only answers requests that name it (`Host`), so another web page cannot read or
write through the browser. Writes need the page's own header. A non-loopback `--addr` is refused unless
`--token <secret>` (or `$ZMINA_UI_TOKEN`) is set: the page then needs `?token=` on a page once on a new device (it signs in a session, see Sessions); on this machine `zmina ui` signs the browser in with a one-time login code, and the address it prints carries no token.
On loopback with no token given the page still needs one — loopback keeps out other machines, not another account or
process on this one, and the page types into every role: `zmina ui` makes a token for the run that nobody types. The
browser it opens signs in with its one-time code, `zmina ui` again opens the running one signed in, another browser
signs in with a code from `zmina ui connect`; a browser signed in to an earlier run signs in again the same way. Any other
client gets 401, the terminal socket included.
Live over server-sent events; the files are inside the binary. Every snapshot carries the version of the zmina that
serves it (`version`): a page left open across an update (the phone's home-screen app stays alive for days) shows
«New version of zmina. Reload» and keeps it until pressed, and loads again by itself the next time it goes out of sight. Each update is patched in: what did not change stays
the very element it was, so its focus, its scroll and an agent's reference to it hold; an element with a handler is
always the one just drawn, so it acts on what it shows (`testdata/patch.html` checks it in a browser).

### Sessions

A browser signs in once — `?token=` on a page, a one-time login code, or a six-digit sign-in code — and then holds a
**session**: the cockpit makes a random 256-bit id, keeps only its SHA-256 with when it began, when it was last seen
and when it ends in `~/.zmina/ui-sessions.json` (0600), and puts the id in an HttpOnly, SameSite Strict cookie
(Secure over TLS). The token is never in a cookie, and a cookie that carries it (an earlier zmina's) signs nobody in;
the browser drops it and signs in once more. A session ends 30 days after it was last seen and at the latest 90 days
after it began; the file keeps 64 at most. A script may present the token itself as `Authorization: Bearer <token>`,
request by request, with no session. The stream and the terminal socket pass the same check, and a session ended
while one is open closes it within seconds.

- `zmina ui sessions` lists them: the short id (8 characters), when each signed in, when it was last seen, when it ends.
  `zmina ui sessions --revoke <id>` ends one by the id listed (a unique start of at least 4 characters),
  `zmina ui sessions --all` ends every one. They edit the file; the cockpit need not run, and one that runs sees it on
  its next request. Changing the token does not end sessions: revoke them. The cockpit's page has «sign out» in its
  bottom line (the lean layout).
- A wrong token, login code or sign-in code counts against the address it came from (the connection's peer; behind an
  `--allow-host` proxy on loopback, the last address the proxy put in `X-Forwarded-For`; an IPv6 address counts as its
  /64) and against all addresses together. Five wrong tries from one address are free, then each further try waits
  5 s, 10 s, 20 s … up to 5 minutes (`429` with `Retry-After`; the secret is not looked at meanwhile, so the right one
  waits too); 30 from all addresses do the same for everyone. A right secret clears the address; 15 quiet minutes clear
  the counts. The counts are in memory: a restart starts again. A proxy that does not set `X-Forwarded-For` shows every
  client as one address.
- `--token` (or `$ZMINA_UI_TOKEN`) must be at least 16 characters, or `zmina ui` refuses to start; with none given it
  makes a long one for the run. Prefer the environment: an argument shows in `ps`.

### Connect a phone

`zmina ui connect [--qr]` (old name `zmina connect`, which runs it), run by the owner in his own terminal on the machine where `zmina ui` runs (not through a
role: the code would land in its transcript), prints the addresses the cockpit answers on
(tailnet first, then the local network, the `--allow-host` proxies as `https://`, and this machine's own address
last) and a fresh one-time six-digit code to type on the sign-in page: single use, 5 minutes, 5 wrong tries, one a
minute and 10 an hour; the code is the last line, `Code: 123456`, the addresses above it. It needs no notifier. The cockpit makes the code and keeps it in its memory only; zmina
connect asks for it with the handoff secret of `~/.zmina/ui.json`, from this machine only (loopback, or the
cockpit's own address), and the code is in no file, log line, argv or environment. `--qr` also draws the first
address a phone reaches as a QR code — the address, never the code. A cockpit on loopback with no token given
answers with its own addresses only (a code there signs in another browser of this machine). No cockpit running, or
an older one (one with no token at all, or no codes): it says so, exit 1, with the line that starts one. Anyone who reaches the sign-in page can spend a live code with 5 wrong guesses, and, guessing on, keep
`zmina ui connect` short of codes for the hour: keep the cockpit on a tailnet or behind a private proxy (`?token=`
signs in regardless). A recorded cockpit is asked only while its process runs and at an address of this machine,
and the handoff secret is taken only from this machine — not through a proxy (an `--allow-host` Host or any
forwarding header), where every request looks local. The cockpit is per machine, so no crew is named; `zmina ui connect <node>` runs it on that node over this
node's address for it (as `zmina ls <node>/<crew>`), the code coming back over ssh.

In 5 minutes, with Tailscale on this machine and the phone:

```
export ZMINA_UI_TOKEN=$(openssl rand -hex 24)   # once; keep it in the launchd plist (0600), not in argv or a profile
zmina ui --addr "$(tailscale ip -4)":7517 --no-open
zmina ui connect --qr                              # scan the address, type the code
```

The phone stays signed in as a session (see Sessions). To have the page send codes as well, a `--code-command` (or `$ZMINA_UI_CODE_COMMAND`) reads the message
on its stdin, e.g. ntfy: `--code-command 'curl -fsS -d @- ntfy.sh/<private topic>'`; mail:
`--code-command 'mail -s "zmina code" alex@example.com'`.

