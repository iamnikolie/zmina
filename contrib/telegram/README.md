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

**The digest**, once a day at `digest_at`, one screen: a line "new · closed · waiting (was N)" against the last digest,
the first three that wait (decides first, then what holds a role, then the oldest; what went as its own message in the last
day is left out) each with its buttons, and "more N · /todo". What waits is each crew's `zmina todo ls --json`, read whole
or not at all: a crew that does not answer, or says its list is not complete, is named as a gap, and nothing of it counts as
closed.

**Answers.** A button runs the argv the event gave for it (`todo answer|yes|done … --by <name>`, `choose … --dialog`), and
only when that argv is the one the hub builds itself from the event: a yes only with the `--rec-sum` of the recommendation
shown whole on the card, a crew push's yes only with its `--action-sum` beside its whole diff. Words are a reply to the
card (2000 characters at most). `/todo` lists everything that waits. Only the owner's user id, in a private chat with the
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
| `cards/<key>.json` | a card: the last event of an item (typed), its message ids, `sending`, `closed` |
| `<crew dir>/plugins/<name>.d/spool/*.json`, `in/<crew>/*.json` | events as they came; the spool is the outbox, a file goes once it is done |
| `digest.json` | the day and the ids that waited in the last digest (the "was" of the next) |
| `updates.json` | Telegram's offset; claimed before an update is acted on, so it is also the command journal |
| `quarantine/` | spool lines that do not read, kept as they came |

Every file is read by one function, `load[T]`: a strict decode into its type with unknown fields refused, then the bytes
must be those the hub itself would have written, then the type's own check. A file that fails takes the corrupt path:
nothing is changed or sent on its account, the file stays byte for byte, the owner is told, and the rest goes on. A wrong
type (a time that is a word, a text that is an object) cannot get through the first step; there is no list of checks to
keep complete.

- An update is acted on at most once: the offset past it is written first; when that cannot be written the command is
  refused, not run without it.
- A card is marked `sending` before it is sent; a hub that stopped in between marks it "may not have arrived" instead of
  sending it again blindly.
- A spool line that does not read is moved to `quarantine/` and the owner told; it is never retried.
- An `answered` for a card already closed, or never shown, sends nothing.

## Tests

`go test ./contrib/telegram` runs everything against a fake Bot API and a fake runner: no network, no token, no ssh.
