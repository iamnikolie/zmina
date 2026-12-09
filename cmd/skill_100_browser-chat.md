## Browser chat

`zmina ui` opens **Chat** (`/chat.html`) for a selected node, crew and role. The ordinary
`/terminals.html` entry redirects to Chat; `?view=terminal` explicitly opens the raw terminal.
The compact chat has native scrolling, sanitized Markdown replies, a message form, Clear/Undo,
and browser dictation preview (HTTPS; RU/UK/EN). Dictation never submits automatically. Drafts persist in local storage, scoped to node/crew/role. Sends are committed to an IndexedDB outbox
before the draft clears or network delivery begins. The outbox survives tab closure/relaunch, retains each
message's original destination, ID and text, and retries transient failures with backoff (up to 30 seconds).
It holds at most 128 messages / about 1 MiB of text; storage refusal keeps the draft and sends nothing.
Permanent failures stay visible with Retry delivery and a confirmed Remove saved message action. A failed
message blocks later messages to that destination, while other destinations can progress. Typing is never auto-focused.
The chat frame follows visual viewport height and panning on mobile keyboard resize/scroll; only
the conversation scrolls. Pinch zoom remains enabled.

`GET /api/chat?node=&crew=default&role=developer` reads the role's current or last matching-runtime
session. Visible Claude transcript messages and Codex rollout message records are read locally on
the destination; developer/system instructions, thinking and tool records are excluded. At most the
last 8 MiB of a transcript are read; each response page retains up to 200 messages / about 1 MiB of text.
Pending receipt display is also bounded to 200 messages / about 1 MiB; full queue inspection remains in Terminal.
An optional opaque `cursor` query resumes after the cursor's message when it and the 49 before it are unchanged in
that session (the cursor never stands on a `provisional` end — a slash command as typed, which Claude Code replaces
once it records the command, or a command's line before its output: the next page sends it again as it stands, and the
page drops the provisional rows it had; so a `/compact` is no history gap) (messages leaving the 8 MiB tail as the transcript grows are not a change: the client has them); `more`
asks the client to fetch the next page immediately. `reset` replaces the client window when the session or that run
changed; `history_gap` explicitly reports unavailable/edited history in the same session: the cursor's message gone,
or an edit among those 50. A cursor from an older zmina resumes on its whole prefix, as before. Cursors are carried inside
the signed mesh request. Old clients and workers continue using full recent snapshots. The browser saves
up to 1000 messages / about 4 MiB of text for each of its 20 most recently saved conversations and resumes
from the saved cursor after reopening. Saved views are labelled while reconnecting. This is recent history,
not an unlimited archive or offline app shell. Polling refreshes replies every three seconds; this version
does not stream token deltas or render structured tool cards.
Both runtimes share one Markdown renderer: tables keep readable column widths inside labelled horizontal
scrollers, code blocks preserve whitespace and expose Copy, and lists/checklists/quotes/long links have
bounded layout. Raw HTML/XML is escaped as text; image references are explicit links without automatic
fetching. Unknown fenced languages, diagrams and math remain readable source. Malformed rendering falls
back to literal text. Browser regression fixtures live in `internal/ui/testdata/chat-content.html`.
Codex environment context and injected AGENTS instructions are omitted using runtime content provenance,
not by matching user-written XML. Only browser messages bearing their owner request ID are labelled You.
Unmarked terminal/crew input is a compact Session message with full text collapsed; its author is not guessed
from name-like prefixes. Explicit owner text is preserved even when it looks like a runtime envelope.
Runtime task notifications appear as background events with status, summary and result. IDs, file paths
and event output stay in collapsed technical details; they are never labelled as owner messages.
A command run at the role's Claude Code prompt (`/compact`, `/model`, `/clear`) is one quiet centred line with its
time («Context compacted · 12:14», «/model · Set model to …»), never a bubble (D-17): the typed line, the recorded
`<command-*>` elements and the `<local-command-stdout>`/`stderr` it printed fold into it, hook lines dropped; a tap
on a line with more output (`/context`) opens it under the line. A command that is a prompt (a skill) shows as
`/name args`. Terminal escapes are taken out of every text Talk shows,
also of text an older node sends.

`POST /api/chat/send` accepts JSON `node`, `crew`, `role`, `id`, `text` (X-Zmina header required).
Acceptance is saved in the role's durable queue before delivery. An unchanged retry ID returns the
same acceptance; changing text under that ID is refused. Request identities remain for at least seven days,
plus any still queued, failed or awaiting terminal delivery. A role retains at most 4096 receipts; when full,
new acceptance is refused instead of evicting identities inside that window. Snapshots advertise this guarantee
as `retry_window_seconds`. The browser checks the destination before sending and never automatically repeats
an uncertain send to an older worker without that guarantee. Automatic retries stop six days after the first
network send attempt; expired entries require inspection before a new send. This protects bounded retries,
not unlimited exactly-once execution.
Messages wait for the ordinary idle/empty-prompt checks; neither a busy role nor a native draft/dialog
is overwritten. A Claude role gets the owner's message as he would type it at its prompt: typed into its input line,
whole, line breaks kept (each as Ctrl-J, the text in pieces of 200 characters so Claude Code never takes it for a
paste), his files listed after it, `[zmina chat <id>]` in front — his own turn, not another session's message and no
inbox to read; also at once when the role's turn ends, not at the next beat. Only a line Chat made a receipt for is
typed so: text that merely starts with `[zmina chat` (a peer's `zmina send`) is posted as any line, so no other
session's words read as his, and every other typed line (a queued line, an answer typed into a question) still goes as
one line, its breaks as spaces. A Codex bridge takes one line: a message with line breaks or over 1000 characters is
stored whole in the crew inbox, and the line says they are the owner's own words and where they are. Delivery states distinguish local storage, a send in flight (`Uploading <file>…`, then `Sending…`; a fresh
message reads so at once while the network is there and nothing before it to that role is stuck), server queueing,
sent to the role, and `accepted`; the line under the field speaks only when the device is offline: only a matching owner-message ID in the runtime's visible transcript proves agent acceptance. A line
posted to a Claude role's inbox socket (an earlier zmina posted the owner's messages too) shows there as Claude Code's meta line from a peer (`Another Claude session
sent a message:` and zmina's `[zmina:<tag>]`), a Codex bridge's with the tag: both are read as the owner's message
once its ID is one of the role's receipts; such a line with an ID no browser sent is shown as a session message.
Acceptance does not mean successful task completion. A send without that evidence remains unconfirmed,
including after the conversation changes. The form also exposes delivery failures. Failed delivery remains inspectable with
`zmina lines`; restarting the browser does not discard accepted work.

**File attachments.** Attach file opens the native file/photo picker; up to four files, each at most 8 MiB.
The draft shows them in one row above the field (D-18): an image as a 64 px tile of itself, another file as a tile
with its kind and size («PDF · 412 KB»), each with a ✕ on its corner; a tap previews it. The phone's field has no
clear-draft ✕; the Latest arrow sits right of the column just above the composer, and hides on the phone while the
field has the focus. File-only messages are allowed. Draft files and accepted sends
retain their immutable Blob bytes in IndexedDB, scoped to the original destination; queued file bytes are
bounded to 64 MiB in total. A failed upload keeps the message and its files for an explicit retry.

`POST /api/chat/upload` accepts `node`, `crew`, `role`, and `upload: {id, name, data}` (base64 bytes).
The ordinary write guard applies; `chat/upload` and `chat/file` over mesh require the owner's signature.
The destination stores files atomically in its crew's `chat-files/<role hash>/<file ID>/` with private
permissions. IDs are immutable: a retry returns the same metadata, changed filename/bytes are refused.
Storage is bounded to 256 MiB / 1024 files per crew; files stay until explicitly removed from disk, so a
queued task never loses its attachment through automatic expiry. No external upload service is used.
Snapshots advertise `attachments_supported`; older workers refuse files explicitly instead of sending
only the text. Upgrade remote workers before attaching files to them; a laptop install updates local roles only.

`POST /api/chat/send` additionally accepts `files: [attachment ID, ...]`. Every ID is resolved inside that
role's storage; content metadata participates in request deduplication. Agent input includes quoted local
paths and names, using the existing full-message inbox; the agent opens them with its own file-reading
tools (including images/PDFs where supported). The owner's files sit above his bubble (an image-only message has
none): images as thumbnails (one in its own shape up to 240 × 300; two 118 px squares side by side; three a 240 px
block, the first 158 × 240 on the left, the others 78 × 118 stacked right; four a 2 × 2 block, «+N» past four; the
block's outer corners round, its inner ones near square), other files as chips with their kind and size in KB or MB. An image's tile has its final size from the first frame —
the size measured when it was picked, or the one its node keeps (`width`/`height` in the upload's metadata, as shown,
its EXIF orientation applied; for a file stored before, read once from the file's head; a 240 × 180 box when neither
works) — filled until its picture decodes, which then fades in; no alt text paints. The picked bytes draw it for as
long as the page lives, so sent and then seen it never loads again. While they go up an image's tile shows a ring that
fills with its bytes, a chip «Uploading · 40 %», and the line under the bubble says «Uploading <name>…», or «Uploading
2 of 3…» for several; a failed message's images are dimmed under one retry disc over their block, and a tap anywhere on
it retries the message, as Retry delivery does (never the viewer). They come from
`GET /api/chat/file?node=&crew=&role=&id=`, a download (octet-stream, no-sniff, uncached); `&inline=1` serves it
inline only when its first bytes are a PNG, JPEG, GIF, WebP or PDF — uploaded HTML/SVG is never executed or embedded.
Files are never executed automatically.

**A role's files.** A path a role names in its message (absolute or `~/…`, in code or not) shows as its file when the
role's node may serve it: a PNG, JPEG, GIF, WebP or PDF by its extension and its first bytes, a regular file of at
most 8 MiB under the role's dir, a worktree of one of its tasks, or the system temp dir (`$TMPDIR`, `/tmp`) after
symlinks. Any other path stays text. A list, paragraph or code block that is only such paths becomes a gallery in its
place (one image in its own shape up to 420 px, more as square tiles three a row, six at most, each with its name); a
path in a sentence becomes its file name, linked, with the preview under that paragraph; a PDF is a chip. A file a
Claude role sends with Claude Code's `SendUserFile` (made for the claude.ai app) is its message in Talk too: the
caption, then the delivered paths as a block of their own, shown as above. Such a file is served wherever it is (Claude
Code delivered those bytes to the owner already), by the very path the role's current or last conversation sent, while
it is that file — no link anywhere on the path, the size Claude Code recorded, neither written nor its inode changed
since the send (mtime and ctime), one link only — with every other check as above; a path a role only names still has to be under the roots, so it copies the file there
first. Every role hears this at boot (`shift.FilesRule`), so it never says a file is in the chat when it went only to
Telegram.

**What a role looked at** (D-20). The images a Claude role opens for itself with Read (screenshots of its own checks,
page renders) are one quiet strip per turn: «Looked at N images», then 56 px tiles in the order read, five at most — the
fifth «+N» — all of them when opened; a tap opens the viewer over that strip (`Looked at · 3 of 14` under the name).
The strip stands over the reply that closes its turn; while the turn is in work it stands last, over the working line,
and grows there (it and every message since the turn's first image are `provisional` until the turn is over, so it
moves over the reply without a history gap). A file read twice is one tile, its newest picture; a file the role also
sent that turn shows only in the sent gallery; the owner's own attachments, PDFs, errors and bytes that are not the
image they claim are left out; no image, no strip. Claude Code keeps each such image in the transcript, so Chat serves
those bytes — the picture of that moment, whatever the file became since — and reads no file on disk for it:
`GET /api/chat/looked?node=&crew=&role=&key=` (`&thumb=1`: a JPEG thumbnail, its long side 168 px), the owner-signed
mesh op `chat/looked` for a peer's role. An image that left the transcript's last 8 MiB is no longer served.
`POST /api/chat/paths` (`node`, `crew`, `role`, up to 64 `paths`) answers which of them the page shows, with name,
size and type; `GET /api/chat/rolefile?node=&crew=&role=&path=` serves one inline (`&download=1`: as a download).
A peer's are read on its node with the owner-signed mesh ops `chat/paths` and `chat/rolefile`. A tap on an image opens
the viewer over the message's images: full screen on the phone (swipe between them, down to close, Share), a
lightbox on the desktop (arrows, Esc), the role's full path with Copy and Open original under it.

`POST /api/chat/action` accepts the same destination plus `action`: `start` explicitly starts a down
role with its configured settings; `stop` sends one Ctrl+C only when the observed role is actively
working and has no draft/dialog; `choose:<n>:<dialog id>` answers the question on its screen (a Claude Code dialog
with numbered choices: the ❯ on a choice, its footer last) with choice n — only while the session's status is
`waiting` and the dialog's id, a fingerprint of its question and every choice with its description, is still the one given, else refused —
by moving the dialog's cursor there and pressing Enter; `dismiss:<message ID>` sets aside an owner message whose delivery stayed unconfirmed
(its conversation changed before it showed there, or its line is one that needs attention in `lines ls`: it may have reached the role; the page's Dismiss, which takes that line out of `attention required`): it is no longer listed as pending, in any
browser, and its receipt stays so a retry with that ID is still recognised. A message queued, sent or failed is
refused. Messages not yet seen in the conversation stand where they were sent, by time; one not from today shows its
date. Chat does not answer native approval prompts: open **Terminal**.

A question a Claude role asks with AskUserQuestion (`question` in the snapshot while its screen shows it) takes the
composer's place as a card: one part at a time, a tap on a one-choice option moves on, the last part ends on a review
whose **Send answers** posts `answer:<json>` (`{id, items: [{choices: [n…], other}]}`) — one part included. zmina
then presses the dialog's keys, each part checked on the live screen first (the rule Claude Code draws down the left
of a question's text is its frame, not its words); a lone question with ticks is left to Terminal. A question is
answered from Chat once; an answer stopped before its first key is not counted, so it may be sent again. Sent, the
card goes at once and the line under the field says `Answered · <choice>` (a question still on the role's screen 10 s
later: the state line says it needs input and points to Terminal); refused, the card stays on the review with
the answers chosen and `Not answered · <why>` under it.
Reading Chat does not resume a Codex thread or attach another native app writer. Chat is not a tmux
attachment and does not pin an idle role against the configured release policy.

**Ids as cards.** Every `T-n`, `L-n`, `A-n`, `S-n`, `R-n` and `LS-n` in a message (not in code or a link; a `<node>/<crew>/` before it stays
part of it and names that crew when the mesh knows the node; with any other prefix, a path, the whole stays text) is
a link. In a run of the role's messages (since the owner last spoke) the first
mention of a piece of work carries its short title after it; a dot before the id says it waits on the owner or is in
work. A tap on the phone opens a bottom sheet, hover (350 ms), focus or a click (which pins it) on the desktop a
popover: the id, what it is (task, parked, ask), its project or who asked, the title, the state in words (Waiting on
you, Working, With <role> — taken, its role not working now, idle since when —, Queued, Waiting on <who>, Parked,
Done, Dropped; Not found on this crew), Left and Latest from the
latest note (`… · left: …`; else the result's summary, a parked item's text, an ask's text), and the path when the
work went through the parked list — a task parked and taken again is one piece of work, `T-1 → L-1 → T-2`: its
title is the first task's, its state the newest item's. Its one answer, only while it waits on the owner, goes as the
todo answer does (`todo yes` the recommendation, `done` a check, else `answer … Yes`), no confirm; a parked head offers
Bring back. «Talk to <role>» (who holds it, the role it was parked from, the role that asked) opens that role's
conversation with the item on the field as a chip; the message goes as `Re <id> (<title>): <text>`, and the owner's
bubble shows `↳ <id> · <short title>` over the text. A line (`S-n`), a reminder (`R-n`) and a lesson (`LS-n`) open as
a card of what `zmina show` says of them (the same code): the id and what it is, the words, where it stands, `why` or
`error` as rows; no answer and no Talk. Their first mention carries a short title too.

`GET /api/items?node=&crew=&ids=T-1,L-2,A-3` (up to 200 ids) resolves them on that crew, closed ones too: per id
`found`, `kind`, `chain` (root first: id, kind, title, state, role, on, project, note, result summary, dates) and
`at`, an `ask`, the head's `state` (`need`, `busy`, `with`, `queued`, `on`, `parked`, `done`, `dropped`), `who`, `since`,
`idle`, `overdue`, the `decision` (`id`, `action`, `text`, `word`), `talk` and `back`. An `S-n`, `R-n` or `LS-n` has `kind`
`line`, `alarm` or `lesson` and a `plain` card (`head`, `lines`, `act`: what `zmina show` prints). The page asks for these
apart from the rest, so a peer that does not know them yet refuses only their request. A peer's crew is read on its own
node with the owner-signed mesh op `item/read`. `POST /api/todo` also takes this node's own crew as `<node>/<crew>`.

Remote `chat/read`, `chat/send`, `chat/action` use the same owner-signed mesh requests and relay routes
as terminals. UI token/Host/CSRF guards still apply. Update gateway, worker and relays before remote use.

