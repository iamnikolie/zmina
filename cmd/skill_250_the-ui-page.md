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

**First visit.** A plain address opens **Board**. A link can instead select Todo, People, Docs or Workspace.
Use the organization selector to narrow the view. The browser remembers the organization.

- **Search and commands** (⌘K or Ctrl+K) opens the browser's index of tasks on the board, agents and document
  metadata in the chosen organization. Search includes work outside the current column filters. Arrow keys
  and Enter choose a result. Escape closes the palette. Pick **Ask about an element** and select a control
  or card, or Alt-click it. The cockpit offers local help and a draft. It does not copy field values or
  page contents. Embedded documents and terminals are explained at the level of their enclosing view.
- **Interface language** in Filters, Menu or Settings switches this browser between English and Russian.
  Task text, document contents and role names stay as written. The separate language for explanations
  and the daily budget still belong to the server.
- **Ask Zmina** explains the current organization or all teams, with the open card in focus. On phones the card
  has its own Ask Zmina button. Opening and refreshing the overview use the local board only. Send starts one
  read-only Claude call with a $0.40 budget. It receives the question, up to eight recent chat lines and up to
  32 ranked observations including short work and task titles. Each question reads the board again. Follow
  a reference to Board, Todo or People to inspect it. Stale crews are excluded from counts. When Claude is
  unavailable the overview still works. This chat cannot answer requests, retry deliveries or change work.
  Clear chat, switch organizations or reload the page to discard the conversation in this tab.
- **Since last visit** compares current cards with this browser's last visible snapshot for that organization.
  The browser keeps card keys and status fields on leaving, without titles or chat. Disappearance alone
  does not imply completion. The first visit has no comparison. **Until morning** checks current crew coverage
  and signals including pending decisions, delivery issues and missing readings. It counts before clipping the
  examples. It makes no prediction about future deadlines or limits. Both views work without a model call.
- **Board** puts agents waiting for you first. Open a waiting agent to see its question, or its profile if
  no question is linked. A question on a role's screen marks its task or the work containing it. The marked
  card leads At work. Without an on-screen question, the highest impact open request appears first.
  A standalone conversation has its own card. The panel offers the original choices,
  recommended first. One press answers a single question. For multiple parts select each answer and send together.
- Each work groups its steps and parts. Filters narrow cards by project and queue reason. Delivery marks work
  missing agreed evidence. Open the work for its checks, handoffs and elapsed time. Done today starts folded.
  The browser remembers folds, filters and the desktop Session width. Drag the divider or use its arrow keys.
  Home resets its width. My session starts closed and remembers your desktop choice. Hiding Session leaves it running. Phone navigation stays below the content.
- **Todo** (`#view=todo`) groups requests, checks and unread results. Its badge counts requests plus checks. When both are clear it shows unread results. The list button searches all cards in that group. The reader keeps the selected item
  in the address, so Back returns to it. Arrow keys move between items in the reader. A recommendation and
  named options are actionable. Mark done completes a check. Mark as seen acknowledges an unread result.
  The current cockpit sends the original recommendation with a yes and verifies it against the open
  record on the receiving node. Refresh a stale card before answering again. Update peers for this check.
  Focus for 5 minutes keeps up to five requests in order. Opening an item outside the set exits focus. Open work shows
  the source even for receipts from previous days. A failed read can be retried and never counts as an answer.
- **People** distinguishes waiting roles from working ones. **Docs** opens a selected document beside its index when space permits. Selecting a document loads its content.
- **Workspace** opens with one pane. Split adds a second pane and Close split combines the tabs.
  Chat addresses one agent. Terminal connects to its live session. A missing addressed node or role
  stays unavailable until refreshed or explicitly reselected. My session is the owner's own command line. A phone uses one pane.

- **Peers** are read in the background over the mesh (`crew/status`, owner-signed and read-only: roles, tasks,
  asks, alarms, every 20 s; spend every 3 min) and cached, so a slow or down peer never holds the page. Each node
  shows when it was last seen: `fresh`, `stale` (no good read for 2 min: its last read stays on the page, marked) or
  `offline` (never read; the error in its tooltip). Off the owner's node peers are listed, not read. Update zmina on
  every peer: an older one answers `update zmina on this node`.
- A peer's answers go to that item's node as an owner-signed mesh write (`todo/act`). The signature names
  the destination node. Update older peers if the page asks for an update.
- Chat and Terminal open in the cockpit or on their own pages. Only the cockpit origin may frame them.
  A role's numbered choices are available through Chat (`chat/action choose`). A choice that needs more text
  can be answered in its Terminal. See Browser chat for the available actions.

- **One cockpit per machine**: a running `zmina ui` records itself in `~/.zmina/ui.json` (0600: its address, pid and
  a handoff secret). A second plain `zmina ui` asks it for a one-time login code (one use, one minute) and opens
  `…/?login=<code>`, which signs the browser in and leaves the address bar; the token is never put in a URL, a
  shell's history or a process's arguments. With `--addr` it binds that address as before; when a cockpit already
  answers there, it opens that one signed in the same way: the handoff secret goes only to the cockpit `ui.json`
  records at that very address, any other is asked with `--token` (or `$ZMINA_UI_TOKEN`), sent as a Bearer header,
  never in an address or a cookie. These calls follow no redirect: a 3xx there is not a cockpit, and neither the
  secret nor the token reaches the address it names. An older `zmina ui` there, without login codes, opens unsigned: a browser not signed
  in uses `?token=` once.

**Sessions up, down, restart.** `POST /api/seat {crew, role, action: up|down|restart, as?}` (the buttons on a People head, below) does what `zmina up <role> [--as N]`, `zmina down <role>` and `zmina restart <role>` do, in the cockpit's own process, as `ui`, and answers `{line, seat}` (`seat`: `dev` or `dev#2`). A copy is named `dev#2` or by `as` (2 to 9). `up` with no copy named on a role with `instances:` starts the next free seat: the lowest copy that is down, the role itself being copy 1. The state's roles carry `instances` (1 without the key), `next_copy` (that seat, empty when none can start) and `can_up` (why, in a sentence) on the role's own row, not its copies'; the board's `seats` carry them too. Refused with a plain reason, 409: every copy up, or the role up with no `instances:`; `down` of a seat that is not up, or of the dispatcher (it stays up: `zmina down --shift`). 404: no such crew or role. 501, «not on this machine yet»: another node's crew (`<node>/<crew>`).

The buttons sit on a People head, in a row under the state line and left-aligned with the name: an agent at work or idle shows «Restart», «Stop» and «Workspace» (open the role in the Workspace); an agent that is off shows «Start» (`up` for that seat) instead of the first two; a family head, or a role with `instances` above 1, adds «+ <next_copy>» (disabled, its title the role's `can_up`, when `next_copy` is empty; a role with one copy that is down offers «+ <role>»). Grid tiles have no buttons. Stop and Restart wait 5 s: the line reads «Stopping in 5 s» or «Restarting in 5 s» and the button turns into «Undo»; the request is sent only when the 5 s run out. Below 861 px the text buttons fold into one «⋯» menu. A crew on another node shows the buttons disabled («Not on this machine yet»).

**The dispatcher's page.** A crew's dispatcher opens in People as its own page (D-26): its day (each step with the order or the model that took it, and what the model's runs cost) beside the rules it works by: where work goes (the routes, a row each), the standing orders (each with how often it fired this week), the owner's notes, the limits used of allowed. Read-only: a rule changes by the owner's word to the session, which edits the crew file. `GET /api/dispatch` answers one object a local crew. The rules' texts (each order's `says` and `why`, the `notes`, each route's `what`) come in the owner's language once they are said: a small model says them once for each version of the crew file (its sum, with the texts as zmina words them, so a zmina that words one differently says it again) and each language (the cockpit's, else the crew's `owner_lang`), kept in `plain/dispatch-<lang>.json` of the crew's state and counted in the plain text's daily spend and cap (Plain text). The look that finds none starts the run in the background and answers in English at once; the page asks again every 30 s. When they are ready `lang` is set, the texts are in that language, and the crew file's English is beside each: `said` (an order's `says`), `why_said`, `what_said`, and `notes_said` (parallel to `notes`, empty where a note was not said); the page shows the English as the text's tooltip. An order's id (the chip), the seats and the names the file uses stay as written, and a `says` keeps its arrow (`when → do`), which the page splits it by. A text that lost its arrow, or came back empty, is asked for once more (that try holds only the texts still missing); the texts that passed in either try are kept and the others stay English, and when none passes, or a run that cost money gave no answer, the version is kept as failed and not tried again until the crew file (or zmina's wording) changes. A run that gave no answer and cost nothing is tried again after 10 minutes. In English nothing is run or spent and the page shows the crew file's words. At a cap of 0 or a spent cap no run is started and nothing is spent, but a translation already kept for this version of the file is still shown; with none the page shows English.

**Workspace.** The page's tab after Docs, `#view=workspace`. Start with one pane or restore a saved layout. Split adds a pane side by side or stacked. Each pane has a strip of tabs over one body. A tab is a role as Chat (the Talk panel's `chat.html`) or as Terminal (`terminals.html`), each an iframe that is made when its tab is first shown and kept alive while the tab is open. «+» opens a picker (filter; Enter = Terminal, ⌘Enter = Chat; roles ordered you, work, idle); «Workspace» on a People head, and «Talk to <role>» from a chat, open that role as a tab. Tabs drag within a strip, between strips, or onto the right or lower half of the only pane to split it; the divider drags (min 320 px a pane) and a double click makes it 50/50. A tab is as wide as its content, up to 240 px: the role's name, the crew after it in faint type when two crews have that role (cut first), and a chat or terminal glyph. It shows a dot and a 1 px ring when its role waits for you (`you`), a faint dot when its state changed while the tab was out of sight, and its face dimmed when the role is stopped. Closing a tab never stops the session. The layout is the browser's own: `localStorage` `zmina.workspace.v1` (`{orient, ratio, panes: [{tabs: [{seat, kind}], active}], focus}`), and `zmina.workspace.v1.narrow` below 861 px, where there is one pane, no divider and no switch. The seat is the board's seat key (`<crew key>/<role>`; a peer's crew key is `<node>/<crew>`).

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
«New version of zmina. Reload» and keeps it until pressed, and loads again by itself the next time it goes out of sight.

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
  its next request. Changing the token does not end sessions: revoke them.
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

