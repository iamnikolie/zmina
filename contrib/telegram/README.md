# zmina-telegram — the owner's asks on Telegram

A zmina plugin and a hub. What reaches the owner reaches his phone, and his presses and words go back as his own answers,
through zmina's plugin contract (see "Plugins" in `cmd/skill.md`). One Go program, no dependency beyond the zmina module.

| Class | On the phone |
|---|---|
| `decide` | its own message, with its answers as buttons; at most `decide_per_day` (3) a day, the rest first in the digest; zmina's repeats (`repeat` 1, 2) go as a new message |
| `look` | the digest only; zmina lapses it, and its `answered` closes the card |
| hygiene | never told to a plugin, so never sent |
| `blocking`, `dialog`, `reminder`, an ask with no class | its own message, as the contract tells them |
| crew push (`action: crew-push`) | the diff whole on the card, and a Yes only when the whole diff fits in the message; otherwise "in a terminal" |

**The digest**, once a day at `digest_at`, one screen: a line "new · closed · waiting (was N)" against the last digest
that reached the owner, the first three that wait (decides first, then what holds a role, then the oldest; what went as its
own message in the last day is left out) each with its buttons, and "more N · /todo". A button is short (`1·Да`, `1.2`) and
what it stands for is above it whole (the recommendation, each option numbered); an option whose words do not fit gets no
button. What waits is each crew's `zmina todo ls --json`, read whole or not at all: a crew that does not answer, or says its
list is not complete, is named as a gap, and nothing of it counts as closed. A dialog whose card may not have arrived is on
no list: the digest and `/todo` show it from its card until zmina's `answered` closes it. A digest is written down as an
attempt before it is sent, and recorded as the last one only once it went: one that surely did not go is tried again
later; one that may have gone, or that Telegram refused, is not sent again that day, by this hub or one started after it
stopped mid-send, and the owner is told: that message is owed, after a restart too, until it goes (or may have).

**Answers.** A button runs the argv the event gave for it (`todo answer|yes|done … --by <name>`, `choose … --dialog`), and
only when that argv is the one the hub builds itself from the event: a yes only with the `--rec-sum` of the recommendation
shown whole on the card, a crew push's yes only with its `--action-sum` beside its whole diff. Words are a reply to the
card (2000 characters at most), taken only while the card still asks what that message showed. A button's label is never
cut: a long one says only "Вариант 2" and the words are on the card. `/todo` lists everything that waits. Only the owner's user id, in a private chat with the
bot, is listened to.

## Pieces

```
zmina-telegram plugin                          the crew's plugin: keeps the event on stdin in the crew's spool, exits 0
zmina-telegram serve  [--config <file>]        the hub: one per bot; reads the spools, talks to Telegram
zmina-telegram check  [--config <file>]        reads the config and the token file, and says what it found
zmina-telegram remote --crew <file> --name <plugin> fetch|ack|answer|todo
                                               what the hub runs over ssh on a crew's machine
```

`plugin` sends nothing and needs no token: it writes the line to `<crew dir>/plugins/<name>.d/spool/` and is done, so
zmina's run of it never waits on Telegram. `serve` does the rest from one goroutine that alone changes the state; the poll
of Telegram and the fetch of remote spools only hand it what they got. A crew on another machine is reached with the ssh
argv in the config; there the same binary runs `remote`, which checks an answer's argv again before it runs it.

## Setting it up

1. Build and put the binary where the crew's ticker and the hub find it, on every machine with a crew:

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
     "digest_at": "09:00",
     "timezone": "Europe/Lisbon",
     "crews": [
       {"label": "laptop/acme", "crew": "/home/alex/acme/crew.yaml"},
       {"label": "box/site", "crew": "/srv/site/crew.yaml", "ssh": ["ssh", "box"]}
     ]
   }
   ```

   `owner_id` is your Telegram user id. Optional: `name` (the plugin's name, default `telegram`), `state` (default `state`
   beside the config), `decide_per_day` (default 3), `digest_at` (`off` sends none), `bin` per crew (the binary on that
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

5. Run `zmina-telegram serve` as a service (a launchd agent or a systemd user unit) on the machine whose ssh reaches the
   others. One hub per bot: a second one on the same state refuses to start.

## State

The hub keeps as little as does the job, in its `state` directory:

| File | What |
|---|---|
| `cards/<key>.json` | a card: the last event of an item (typed), its messages (each with the content it showed), `sending`, `closed` |
| `<crew dir>/plugins/<name>.d/spool/*.json`, `in/<crew>/*.json` | events as they came, each file named by when and the sum of its line; the spool is the outbox, a file goes once it is done |
| `in/<crew>/taken/` | a receipt per remote file taken (done, or quarantined as it came): the very bytes taken, under its name, until its spool there no longer has it |
| `digest.json` | the last digest that reached the owner: its day, message, and the ids that waited (the "was" of the next); and `attempt`, the day and time of a digest sent whose end is not known, written before the send (alone, its day empty, before the first digest arrives), and `told` once the message saying so went |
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
  sending it again blindly. The digest's `attempt` is the same for the day's digest: a hub that finds one not told
  sends none that day and tells the owner; `told` is written only once that message went (or may have), so one that
  surely did not go is told again after a restart.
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
