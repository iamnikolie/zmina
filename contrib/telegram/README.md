# zmina-telegram — the owner's asks on Telegram

A zmina plugin and a hub. What reaches the owner reaches his phone, and his presses and words go back as his own answers,
through zmina's plugin contract (see "Plugins" in `cmd/skill.md`). One Go program, no dependency beyond the zmina module.

| Class | On the phone |
|---|---|
| `decide` | its own message, with its answers as buttons; at most `decide_per_day` (3) a day, the rest are not sent and are read with `/todo`; zmina's repeats (`repeat` 1, 2) go as a new message |
| `look` | not sent: read with `/todo`; zmina lapses it, and its `answered` closes the card |
| hygiene | never told to a plugin, so never sent |
| `blocking`, `dialog`, `reminder`, an ask with no class | its own message, as the contract tells them |
| crew push (`action: crew-push`) | the diff whole on the card, and a Yes only when the whole diff fits in the message; otherwise "in a terminal" |

**Commands**, the owner's alone, in his private chat with the bot; each is claimed in the journal before it runs, so it
runs once:

| Command | Does |
|---|---|
| `/todo [crew]` | everything that waits, by crew, one line each: the todo, and every role that stands on a question on its screen; then what roles decided without him, for his review (8 a crew) |
| `/status [crew]` | each crew's pulse: the ticker's line of `zmina ls` as it says it, and its roles that are up (status, for how long, context, tasks) |
| `/d <crew> <text>` | the owner's own line to that crew's dispatcher: `zmina send --when-idle -- <dispatcher> <text>`, run from no role |
| `/help` | the commands |

A crew is named by its label (`box/site`) or the label's last part (`site`), in any case; for `/todo` and `/status` an
unambiguous start is enough, for `/d` it is not (a write is never guessed). White space of any kind parts the command, the
crew and the text (a space, a tab, a line break, a no-break space, as a phone writes them), and a command takes its
`@botname` and any case. No crew: every crew. What waits is each crew's
`zmina todo ls --json`, read whole or not at all: a crew that does not answer, or says its list is not complete, is a line
that says so. A dialog is on no todo: `/todo` lists every role that stands on a question on its screen as zmina reads it
(`zmina ls --json`), whoever was told of it, unless an open card here is provably of that very wait: only a long wait's card is, whose id
names the moment the wait began. An ordinary dialog card hides nothing, its own question's included: its id names the
question and a one-shot mark, not the wait, and a card of an earlier wait of the same question (its event held in a
spool, its close never come) cannot answer this one; so such a role is listed beside its card, twice rather than
hidden. And a dialog whose card may not have arrived (a
turn's question too, which is on no screen) from its card, until zmina's `answered` closes it. A `/d` text is folded to one line, 1 to 2000 characters, and is one argument after `--` in an argv the
hub builds (on the crew's machine, from the text sent on stdin, never on a command line); the dispatcher is the crew file's.
The line is the owner's own, as one he types in a terminal.

**No daily digest.** The hub sends no overview of its own: a look, and a decide over the day's cap, reach the phone only
in `/todo`; a card that may not have arrived is not sent again, and an uncertain dialog is not brought back each day, only
listed in `/todo`. A config that still names `digest_at`, with any value, `null` included, is refused.

**Answers.** A button runs the argv the event gave for it (`todo answer|yes|done … --by <name>`, `choose … --dialog`), and
only when that argv is the one the hub builds itself from the event: a yes only with the `--rec-sum` of the recommendation
shown whole on the card, a crew push's yes only with its `--action-sum` beside its whole diff. Words are a reply to the
card (2000 characters at most), taken only while the card still asks what that message showed. A button's label is never
cut: a long one says only "Вариант 2" and the words are on the card. Only the owner's user id, in a private chat with the
bot, is listened to.

## Pieces

```
zmina-telegram plugin                          the crew's plugin: keeps the event on stdin in the crew's spool, exits 0
zmina-telegram serve  [--config <file>]        the hub: one per bot; reads the spools, talks to Telegram
zmina-telegram check  [--config <file>] [--reach]
                                               reads the config and the token file, and says what it found;
                                               --reach also asks every crew for its pulse (no Telegram, no hub running)
zmina-telegram remote --crew <file> --name <plugin> fetch|ack|answer|todo|status|d
                                               what the hub runs on a crew's machine, over ssh or the relay
zmina-telegram relay-pipe [--config <file>]    what a relayed machine's ssh runs on the hub's: joins it to the hub
zmina-telegram relay  [--config <relay.json>]  on a machine the hub cannot reach: keeps a line open to the hub
```

`plugin` sends nothing and needs no token: it writes the line to `<crew dir>/plugins/<name>.d/spool/` and is done, so
zmina's run of it never waits on Telegram. `serve` does the rest from one goroutine that alone changes the state; the poll
of Telegram and the fetch of remote spools only hand it what they got. A crew the hub's user does not run is reached one
of two ways, and there the same binary runs `remote`, which checks an answer's argv again before it runs it:

- **ssh**: the config's `ssh` argv runs a command where the crew is: `["ssh", "<host>"]`, or, for a crew of another user
  of the hub's own machine, `["sudo", "-n", "-iu", "<user>"]`. The hub adds `<bin> remote --crew <file> --name <plugin>
  <op>`; both ssh and `sudo -i` join those words into a line for a shell there, so the crew path and `bin` of such a crew
  must be words a shell takes whole (letters, digits, `._/+@,:%=-`); the config refuses others. What the owner writes
  (an answer, a `/d` text) goes on stdin, never on that line.
- **relay**: for a machine the hub cannot reach (a laptop behind NAT, one that sleeps). That machine keeps a line open to
  the hub instead, below.

## The relay

```
laptop                                         the hub's machine
zmina-telegram relay  ──ssh──▶  zmina-telegram relay-pipe  ──▶  <state>/relay.sock  ◀──  zmina-telegram serve
  runs remote ops for its own crews            joins stdin/stdout to the socket          asks: fetch, ack, answer,
                                                                                         todo, status, d
```

The relayed machine runs `zmina-telegram relay` (a launchd agent, below). It runs the `ssh` argv of its `relay.json`,
which ends in `zmina-telegram relay-pipe` on the hub's machine; relay-pipe joins that session to the hub's socket,
`<state>/relay.sock` (mode 0600 in the hub's 0700 state directory: only the hub's user connects). The relay says which
node it is and what its clock says, and the hub takes the line only from a node its config names, of this build's line
(an older relay is refused and logged: update it), a newer line of a node replacing the older.
Then the hub asks it what it would run over ssh, one JSON line a request and one a reply, and the relay runs each as
`remote` does: only `fetch`, `ack`, `answer`, `todo`, `status` and `d`, only for a crew file its own `relay.json` lists,
only under its plugin's name; an answer's argv is checked there again. What comes back goes through the checks of what ssh
brings (a file's sum, receipts, quarantine). A line that ends is opened again after 5 seconds, doubled up to a minute.

```json
{
  "node": "laptop",
  "ssh": ["ssh", "-o", "BatchMode=yes", "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=3",
          "hub.example", "/usr/local/bin/zmina-telegram", "relay-pipe"],
  "crews": ["/Users/alex/acme/crew.yaml"]
}
```

**A write that may have gone.** A write (an answer, a `/d`) carries when the hub stops waiting for it, in the far machine's
own time (a relay says its clock in its hello; over ssh or sudo the hub's clock is taken, one machine's or NTP's), and
the far side does not run it after that: a request that sat in a sleeping laptop's socket is refused when it wakes. The
owner is told "не передано" only when it surely was not done: never sent (no line to that machine), refused there unrun
(expired, not that crew's, no room), or failed by zmina's own word. A run killed before it ended, or that outlived its
time, is unknown as well. A request that went and whose reply did not come (the hub
stopped waiting, the line broke after it was written) is said as unknown: "не знаю, дошло ли … прежде чем слать её
снова, посмотри", and a card stays open. The hub never sends a write again by itself. A relay takes a write
(`answer`, `d`) only with a key that names it by what it does (the same answer to the same question, the same line to the
same crew), and remembers, in memory, every write it ran that may have taken effect: done, or of unknown outcome (its run
outlived its time or was killed). Asked again under that key, after a lost reply, a second press or the very same request
read again, it gives the first run's reply (an unknown one says it was not run a second time) and does not run it twice;
asked while the first still runs, it waits for it until the new request expires, then says unknown. A key is kept 10
minutes after its run and a minute past the expiry of the last request under it, whichever is later, so no request that
could still be run is forgotten; a request may expire at most 5 minutes ahead. One refused, expired or failed there is
forgotten at once, so asking again runs it. At most 1024 keys are kept: with all of them still kept, a new write is
refused unrun ("занято", said not sent) rather than any kept one forgotten. A relay that restarts forgets them all. Over ssh there is no such memory
(nothing is written in a crew's home for it): there an unknown is looked at before it is asked again. A read (`fetch`,
`todo`, `status`) and an `ack` (it removes a file the hub has kept) run each time they are asked.

`relay.json` sits beside the hub's config by default (`--config` names another); `name` (default `telegram`) is the
plugin's name. An unknown key is refused. In the hub's config the crew says `"relay": "laptop"` instead of `ssh`.

A machine that sleeps is a machine not connected: its crews' fetch waits (one log line when it goes, one when it is
back), `/status` and `/todo` say `нет связи с laptop`, a `/d` to it is not passed and says so, and a press on one of its
cards is refused and the card stays open, to be pressed again once it is back. Every other crew goes on as before: each
crew is fetched on its own. The relay gives the hub's user on the hub's machine what the ssh path gives it: the owner's
voice in the relayed crews, as the plugin, and nothing more than `remote` runs.

## Setting it up

1. Build and put the binary where the crew's ticker and the hub find it, on every machine with a crew (on a server with
   crews of other users, one copy of root's: "Running on a server"):

   ```
   go build -o ~/.local/bin/zmina-telegram ./contrib/telegram
   ```

2. The token: make a bot with BotFather and write its token, alone, to a file only you read
   (`chmod 600`). The hub reads it and never prints it; it refuses a file group or others can read.

3. The config, `~/.config/zmina-telegram/config.json` by default (on macOS under `~/Library/Application Support`):

   ```json
   {
     "owner_id": 123456789,
     "token_file": "/home/alex/.config/zmina-telegram/token",
     "timezone": "Europe/Lisbon",
     "crews": [
       {"label": "laptop/acme", "crew": "/home/alex/acme/crew.yaml"},
       {"label": "box/site", "crew": "/srv/site/crew.yaml", "ssh": ["ssh", "box"]}
     ]
   }
   ```

   `owner_id` is your Telegram user id. Optional: `name` (the plugin's name, default `telegram`), `state` (default `state`
   beside the config), `decide_per_day` (default 3), `timezone` (the day the cap counts; default the machine's), `bin` per crew (the binary on that
   machine). An unknown key is refused. `zmina-telegram check` says what it read.

4. The crew file of each crew (the owner's word: `actions:` is never written by a role):

   ```yaml
   plugins:
     - name: telegram
       run: [/home/alex/.local/bin/zmina-telegram, plugin]
       on: [ask, blocking, dialog, reminder, answered]
       actions: [crew-push]       # only if a crew push may be said yes to from the phone
   ```

   Then `zmina plugin test telegram` puts a made-up event through; the hub shows it as a test card.

5. Run `zmina-telegram serve` as a service (a launchd agent or a systemd user unit, `dist/zmina-telegram.service`) on the
   machine whose ssh reaches the others. One hub per bot: a second one on the same state refuses to start, and two on
   different states make Telegram answer one of them 409 (the hub tells the owner once and goes on).

## Running on a server

The hub can live on a server that is always up, with crews of their own users on it and a laptop that sleeps:

```json
{
  "owner_id": 123456789,
  "token_file": "/home/alex/.config/zmina-telegram/token",
  "timezone": "Europe/Lisbon",
  "crews": [
    {"label": "box/site", "crew": "/srv/site/.zmina/crew.yaml",
     "ssh": ["sudo", "-n", "-iu", "site"], "bin": "/usr/local/bin/zmina-telegram"},
    {"label": "box/shop", "crew": "/srv/shop/.zmina/crew.yaml",
     "ssh": ["sudo", "-n", "-iu", "shop"], "bin": "/usr/local/bin/zmina-telegram"},
    {"label": "laptop/acme", "crew": "/Users/alex/acme/crew.yaml", "relay": "laptop"}
  ]
}
```

What each piece needs, and whose hand it is (the hub's code installs, opens or widens nothing):

- **One binary for everyone on the server, root's.** A crew's ticker runs its plugin only when the program is owned by
  the crew's user or root and no one else can write it (see "Plugins" in `cmd/skill.md`), so the hub user's own copy
  cannot be another user's plugin. Root installs one copy that the hub's user and every crew user run:

  ```
  GOOS=linux GOARCH=amd64 go build -o zmina-telegram ./contrib/telegram     # arm64 for an arm server
  sudo install -o root -g root -m 0755 zmina-telegram /usr/local/bin/zmina-telegram
  ```

  Again on every update. Nothing else is installed for a crew: `plugin` writes into the crew's own directory, and `remote`
  reads and acks it there and runs the crew's own `zmina`.
- **sudo** for the hub's user to each crew's user, without a password (`-n`): the hub runs
  `sudo -n -iu <user> /usr/local/bin/zmina-telegram remote …` and nothing else as them. Where sudoers names commands,
  root allows that one binary. Check it, as the hub's user, before the hub starts:
  `sudo -n -iu <user> /usr/local/bin/zmina-telegram remote --crew <crew file> --name telegram status`, or
  `zmina-telegram check --reach` for every crew at once.
- **The token**, alone in a 0600 file of the hub's user, written by the owner; the hub refuses one others can read.
- **The unit**, `dist/zmina-telegram.service`, as the hub's user; lingering (`loginctl enable-linger <hub user>`, root)
  keeps it running while that user is logged out.
- **A laptop's crews** through the relay (above): `relay.json` on the laptop, its `ssh` argv reaching the hub's user on the
  server with a key the owner chooses, and `dist/zmina-telegram-relay.plist` loaded as a launchd agent. The key may be
  held to the relay alone by the server's `authorized_keys`:
  `command="/usr/local/bin/zmina-telegram relay-pipe",restrict ssh-ed25519 AAAA…`. While the laptop sleeps, the server's
  crews go on and the laptop's wait.
- **Each crew file** says the plugin (step 4), with `run: [/usr/local/bin/zmina-telegram, plugin]` on the server. The
  crew file and its `actions:` are the owner's words.

## Cutover from an older hub

The cutover and the rollback are the owner's hand; nothing in this repository runs them. Below, *you* is the owner on his
own machine and keys, *hub user* the user the hub runs as, *root* a step only root can do. `<crew dir>` is the directory of
a crew file.

### What an older hub holds, and what becomes of it

| What the older hub holds | Becomes |
|---|---|
| zmina's record of what it told the plugin (`<crew dir>/plugins/<name>.told.json`) | **carried**: zmina's own file, kept by the plugin's name; keep the name and nothing told before is told again |
| questions on the owner's todo it was told of (decide, look, crew push) | **carried** by zmina: listed by `/todo`; their cards are not sent again, so one whose card was sent by the older hub is answered before the stop (step 3) or, after it, in a terminal as `zmina todo show A-n` says |
| a press on a crew push card, not yet made | **drained**: made before the stop (step 3), or `zmina todo show A-n` in a terminal after it; a press on the older hub's card is answered "a card of the earlier hub" |
| events its spool kept and it has not read yet | **drained**: the crew file points at this hub first and the older hub polls on until its spool is read (steps 4 and 5); anything told after the switch waits in this hub's spool until it starts |
| a question on a role's screen it was told of, still open | **in sight**: `/todo` lists every role that stands on a question on its screen, from zmina's own reading (`zmina ls --json`), whoever was told; answered in a terminal (`zmina peek <role>`), or on a card if zmina tells it again |
| a question a role's turn ended on in plain words, still open | **inventoried** (step 3): it is on no screen and no list; answered before the stop, or in a terminal after it |
| its cards and their message ids, its pinned status message | **not carried**: the messages stay in the chat; their buttons answer "a card of the earlier hub"; unpin by hand |
| its own state (cards, offsets, command journal, any store) | **left as it is**, for a rollback; this hub never reads another hub's files |
| Telegram's updates it took and did not confirm | **taken again** by this hub's first poll: stop the older hub at a quiet moment, not right after a command |

### The order

| Step | Who | Needs running | Command |
|---|---|---|---|
| 1. Install the binary on every machine with a crew; on a server, root's copy | root (server), you (laptop) | nothing | `sudo install -o root -g root -m 0755 zmina-telegram /usr/local/bin/zmina-telegram`; on the laptop `go build -o ~/.local/bin/zmina-telegram ./contrib/telegram` |
| 2. Token, config, `relay.json`; read them | hub user; you on the laptop | nothing | `zmina-telegram check` as the hub user: reads the config and the token file, asks no crew and no Telegram |
| 3. Quiesce: answer what waits through the older hub while it runs | you | the older hub | in each crew: `zmina todo ls` (todo questions), `zmina ls` (roles on a question), and every question told to the plugin as a dialog and still open, a turn's question among them: `jq -r '.told // {} \| to_entries[] \| select(.value.kind == "dialog" and .value.closed == null and (.value.dropped \| not)) \| "\(.value.role)  \(.value.id)"' <crew dir>/plugins/<name>.told.json`; answer each with the older hub or in a terminal |
| 4. Point each crew file's plugin entry at this hub, under the same name (the crew file's words are yours) | you, as each crew's user | the older hub, still polling | the entry of "Setting it up", step 4; `zmina plugin ls` says the program is found; zmina keeps the file's earlier version in `crew.d/history` |
| 5. Stop the older hub's poller and its relay, once its spool is read (its own record of how far it read says so; with no such record, wait one of its polls) | hub user (server), you (laptop) | the older hub | its own unit and agent: `systemctl --user stop <its unit>`, `launchctl bootout gui/$(id -u)/<its label>` |
| 6. Start the relay on the laptop | you | nothing; it tries the hub every 5 s, doubling to a minute, until the hub listens | `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.zmina-telegram.relay.plist` |
| 7. Start the hub | hub user; root once for lingering | the relay (or it connects later) | `systemctl --user enable --now zmina-telegram`; `loginctl enable-linger <hub user>` (root) |
| 8. Look | you | both | from the phone `/status` and `/todo`: every crew answers, the laptop's once its relay is in (up to a minute after step 7); `zmina plugin test telegram` in one crew shows a test card |

`zmina-telegram check --reach` asks every crew for its pulse, ssh and sudo crews included, without the hub; it opens the
relay's socket itself, so it runs only while the hub is stopped, and a relayed crew answers it only if its relay connects
within its 20 seconds: right after step 6, with the relay's first tries failing, it may not. `/status` after step 8 is the
check for those. The ssh key a relay uses and the sudo the hub user has are yours and root's, never this repository's.

## Rollback

The reverse, in the same care:

| Step | Who | Command |
|---|---|---|
| 1. Answer, or note, what waits on this hub's cards | you | `/todo` |
| 2. Stop this hub and its relay | hub user; you | `systemctl --user disable --now zmina-telegram`; `launchctl bootout gui/$(id -u)/local.zmina-telegram.relay` |
| 3. Put each crew file's earlier plugin entry back, the same name | you, as each crew's user | its version in `crew.d/history`, or the entry as it was |
| 4. Start the older hub and its relay | hub user; you | its own unit and agent |

What was told while this hub ran is not told to the older one again (the same record by the same name): it is on the
todo, and a question on a screen is seen with `zmina ls`. Events this hub's spool still holds are not read by the older
hub; with this hub stopped they stay in `<crew dir>/plugins/<name>.d/spool/` (the older hub's own files were never
touched). This hub's `state` directory can stay: nothing reads it while it is stopped.

## Not carried over

What an older hub may do and this one does not, on purpose:

- **A daily digest** or any other overview of its own: decided against; `/todo` is read when wanted.
- **A pinned status widget** that rewrites one message: `/status` answers when asked, and no message is edited behind the
  owner's back.
- **A mode with no buttons**: a card's answers are buttons, or words in reply, as zmina's event offers them.
- **A third-party store for the bot's state**: the hub keeps its own files (below), each read whole or refused.
- **Reading another hub's spool or cards**: a question an older hub was told of is seen in `/todo` when it is on a todo
  or on a screen; a turn's question is not, and step 3 above is where it is found.

## State

The hub keeps as little as does the job, in its `state` directory:

| File | What |
|---|---|
| `cards/<key>.json` | a card: the last event of an item (typed), its messages (each with the content it showed), `sending`, `closed` |
| `<crew dir>/plugins/<name>.d/spool/*.json`, `in/<crew>/*.json` | events as they came, each file named by when and the sum of its line; the spool is the outbox, a file goes once it is done |
| `in/<crew>/taken/` | a receipt per remote file taken (done, or quarantined as it came): the very bytes taken, under its name, until its spool there no longer has it |
| `updates.json` | Telegram's offset; read and claimed before an update is acted on, so it is also the command journal |
| `quarantine/` | spool lines that do not read, or are not the line their file's name carries the sum of, kept as they came; never one over another |

Every file of the hub's own is read by one function, `load[T]`: no `null` anywhere (the hub writes none), a strict decode
into its type with unknown fields refused, then the bytes must be those the hub itself would have written, then the type's
own check. A file that fails takes the corrupt path: nothing is changed or sent on its account, the file stays byte for
byte, the owner is told, and the rest goes on. A wrong type (a time that is a word, a text that is an object) or a `null`
(an empty list that is not `[]`) cannot get through the first steps, and a key in another case or given twice (which the
decoder would take as the field, or take the last of) cannot get through the byte-for-byte one; there is no list of fields
to keep complete.

A spool line is zmina's, read as the plugin contract says: a key it does not know in any case is ignored, a `null` in it
too, given twice too. Its keys are read one by one against the event's type, at any depth, and these quarantine it: a
`null` in a field it knows (zmina writes none, and Go would read it as nothing said), a known key in another case
(`"Class"`: Go would take it as `class`), a key given twice in one object, as written or in another case (Go would take
the last), a known field of the wrong type, bytes that are not UTF-8, a time (`opened`, `lapses`, `closed`) that does not
read, or an `answered` without `closed`: a time is never taken to be now. So does a file whose line is not the one its
name carries the sum of.

- An update is acted on at most once: the journal is read as it is at that moment and the offset past the update written
  first; when it does not read or cannot be written the command is refused, not run without it, and an update below its
  offset is passed over.
- A card is marked `sending` before it is sent; a hub that stopped in between marks it "may not have arrived" instead of
  sending it again blindly.
- A remote crew's fetch runs ssh only; what came is kept by the one goroutine that changes the state, and never over a
  file kept here. The bytes of a name taken already are compared with its receipt: the same are acked again and nothing
  else, others are kept in quarantine, reported, and become the receipt. A file whose bytes are not the sum in its name
  is quarantined and its receipt written before it is acked, so an ack that does not go never quarantines it twice. The
  same bytes in `in/` are kept once; other bytes under the same name there stay as they are (the owner is told, the
  remote file is not acked) until the pass has read or quarantined the file here.
- A spool line that does not read is moved to `quarantine/` and the owner told; it is never retried.
- An `answered` for a card already closed, or never shown, or closed before the card's item was opened (the close of an
  earlier wait of the same id, told again), sends nothing.

## Tests

`go test ./contrib/telegram` runs everything against a fake Bot API and a fake runner: no network, no token, no ssh.
