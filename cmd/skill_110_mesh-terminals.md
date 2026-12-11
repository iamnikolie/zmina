## Mesh terminals

`zmina attach [--node <node>] [--json]` (no role) lists configured roles (including running copies) on this node or
an authenticated mesh peer. `zmina attach <role> --node <node> [--crew-key <key>]` attaches this terminal to an
existing role over the mesh, the way to a node with no address of its own here; `--crew-key` defaults to `default`.
Without `--node` or `--crew-key`, `attach <role>` is the local attach. The old names keep working: `zmina terminal ls
[node]` is `attach [--node <node>]`, `zmina terminal attach` is `attach` with the same words.
Detach with the tmux prefix then `d`. Disconnecting never stops the role. It does not start a role or
resume a Codex thread: the existing tmux process keeps its runtime, profile, environment and usage accounting.

Chat has a **Terminal** link (`/terminals.html?view=terminal`), available on mobile and desktop. Choose a node,
then a crew/role, then Connect. The page carries raw terminal input, output and window-size changes over a
same-origin WebSocket. Session selection and connection actions collapse into a one-row header; Esc,
Tab, Ctrl-C, arrows and Enter live in the actions menu, alongside Edit message and Clear/Undo clear.
The bottom toolbar uses microphone, keyboard, clear-input (eraser) and menu icons; Send shares that row
when a draft exists. Clear terminal input sends Ctrl+E then Ctrl+U (line end, then delete to line start); it never
sends Enter, Ctrl+C, `/clear` or a process signal. Its exact editing range follows the runtime/keybindings
(e.g. the current logical line in a multiline readline editor). Restore input sends Ctrl+Y from the menu for Claude roles;
it is disabled for the Codex bridge's canonical terminal, which has no yank buffer. Clear message/Undo clear
only affects the browser's dictation preview. Neither action clears conversation history. The terminal keyboard is opt-in (Keyboard), never
automatically focused on connection or a touch-key press. Dictate uses the browser's SpeechRecognition /
webkitSpeechRecognition API over HTTPS, with RU/UK/EN selectable in Session. Recognition fills a read-only
message preview without opening the keyboard; Edit explicitly enables editing, Send inserts the reviewed
text and Enter into the current terminal. Dictation never sends automatically, never retries a sent message,
and a draft stays bound to its original node/crew/role. Safari may require Siri/Dictation and microphone /
speech-recognition permission. Unsupported/insecure browsers show an inline explanation. For microphone
access over Tailscale use a private HTTPS Serve proxy; raw HTTP tailnet IP access still supports terminals. Disconnect detaches only the
browser's tmux client. Reconnect opens the same running role; input is never retried or queued after a
broken connection. The clock-arrow button opens terminal History. Scrolling up with a mouse wheel, or pulling downward on
the live screen with a finger, also opens it. This is a stable, read-only history snapshot (up to 10000 lines / 2 MiB), fetched through an owner-signed
`terminal/history` mesh operation. For Claude roles, visible user/assistant messages come from the recent
saved session transcript (at most its last 8 MiB read); thinking, internal metadata and sidechains are
excluded. This supports full-screen Claude sessions whose alternate screen leaves no tmux scrollback.
Other roles, or a role without saved messages yet, use tmux's retained scrollback.
Scroll it normally; reaching its bottom or pressing Latest returns to the live PTY. Reading history never
enters shared tmux copy mode, sends agent keys or stops live output. Snapshots are scoped to the connected
node/crew/role and cancelled on disconnect/switch. This is recent text history, not an unbounded archive: output beyond these limits, discarded tmux lines
and hidden full-screen tool panes are not reconstructed. Update remote
nodes to support this additional operation.

Down roles are listed but cannot be attached; start them from an existing dispatcher
terminal or the CLI, then Refresh roles. Terminal attachments count as attached clients, so the ticker's
existing idle-release/clear rules respect an owner using the terminal.

Remote terminal access is an **owner operation**, unlike dispatcher-to-dispatcher data notes. Run the UI or
CLI on the mesh node holding `owner.key`; keep that key on that one node. Every connection uses the ordinary
mesh node certificate handshake, then the destination requires an owner signature bound to its fresh
challenge, the terminal operation and, when both nodes say `terminal_v2` in their signed hellos, the destination
itself (its key, and its name in the request's `to`; every operation, reads too): a peer that was handed an owner
request cannot pass it on to a session with another node, which refuses it. A node takes the old form too (no node
named) until `zmina node strict on`, and says so in the log (`terminal-unbound`). A certified peer alone cannot
open a terminal. Local terminals need
no mesh enrollment. The UI's token and Host guard still apply; WebSocket upgrades additionally require an
exact same-origin browser. For Tailscale, bind the UI to its tailnet address with `--token` (or
`ZMINA_UI_TOKEN`), or keep it on loopback behind a private reverse proxy that preserves Host/Origin and
supports WebSocket upgrades. For the latter use `--allow-host <exact-hostname[:port]>` with the token to
allow that proxy hostname through the loopback Host guard (repeat or comma-separate for multiple hosts). Open `?token=...` on a page once: it signs the browser in and sends it to the page without the token (the token is never kept in a cookie; see Sessions below). Secure is set on the session cookie for native TLS or HTTPS forwarded by a loopback proxy on an explicitly allowed hostname. Missing authentication returns an uncached HTML sign-in hint; with a token, a device that is not signed in gets a sign-in page that takes a six-digit code instead: one `zmina ui connect` printed on this machine (see Connect a phone), or, with `--code-command <shell command>` (or `$ZMINA_UI_CODE_COMMAND`; needs a token), one sent when the page asks: **Send code** runs the command with the message on its stdin (never in its argv; its output is dropped), so it reaches the owner through their own notifier — e.g. a Telegram bot's send command reading the text from stdin; the chat and the bot stay in that command, not in zmina. The code is six digits, single use, 5 minutes, ended by 5 wrong tries; one may be asked for a minute, 10 an hour (a failed send counts). A sent code and a `zmina ui connect` code live apart: asking for one never replaces the other, a wrong code counts as a try on each live one, a right one spends only its own. A right code signs in like `?token=`. Every send, refusal and wrong try is logged to the server's stderr without the code. `?token=` keeps working on a page.

The mesh uses its existing SSH/command addresses, not a separate terminal port on each worker. If the destination
has no direct address, a learned `Through` route opens authenticated live tunnels through intermediary nodes
the owner named relays on this node (`zmina node peer add <n> --relay`);
the original caller still authenticates the destination and signs its terminal request. Every hop must be
online. Streams are never stored in the message outbox; they have no offline delivery. Route loops/hops are
bounded.

**Call-back: a node with no address.** A node no peer can dial (a laptop that reaches a server by ssh on its own sync
rounds) gets live calls only while it calls in. A node that has live work for such a node (no address, no relay) does
not fail it: the work waits (a hop says `waits for <node> to call in`). The node with no address, in its sync round
with that peer (the ticker's, every minute, and `zmina node sync`), asks whether a live call waits for it
(`call/back`, only to a peer that said `call_back` in its hello); when one does, its own stream carries it, the
called node as the caller: each call a whole session of its own, which the node answers as `zmina node serve` would
and authenticates end to end (only the node it called may open one; at most 64 a call-back, each holding at most
32 MiB it has not read), then the sync goes on. It comes after the session's first round, so lines move in every
session, and it gets the time the caller asks for: a few seconds less than its held session (the ticker's: 35 s),
at least 20 s, at most 60 s. What it does not finish, the next call-in goes on with (a conversation's transfer goes
on where it stopped). A caller that breaks off ends the call-back's work at once; one that does not end it is not
waited for past 10 s. A node whose zmina did
not say `call_back` is never waited for: what needs it is refused, naming the update. Today the work kept for a
call-back is a hop (Roaming). Update zmina on the gateway, destination and any relay before using this protocol extension; older
nodes continue exchanging ordinary notes but do not support terminal operations. The browser assets are
embedded locally (xterm.js, MIT); no CDN is required.

