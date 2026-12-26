### Cleanup — what closed tasks leave on the machine

A task's worktree goes with `worktree_gc`, its records with `retention`. What the work made **outside** them stays for
ever: a database container for one task, a stand, a browser profile, a volume. Nothing ties it back to the task, so
nobody removes it, and a disk fills with the leftovers of work that was closed weeks ago. `cleanup:` in the crew file
(default off) has the ticker clear them once every 24 h, and run the crew's own daily commands:

```yaml
cleanup:
  after: 7d                              # a task closed this long ago (default 7d, at least 1d)
  timeout: 5m                            # the most one command may take (default 5m)
  leftovers:                             # kinds of thing a task leaves, each under a name of its own
    db:
      list: docker ps -a --format '{{.Names}}'   # prints the names there are now, one a line
      name: "db-t{task}"                         # which of them are a task's: {task} is its number (T-12: 12)
      remove: docker rm -v {name}                # run once for each name whose task is closed long enough
    stand:
      list: [ls, ~/stands]
      name: "t{task}*"                           # * is any run of a name's characters
      remove: [~/bin/stand, rm, "{name}"]
  daily:                                 # run once a day as they are, in this order: what can be rebuilt
    - docker container prune -f --filter until=72h
    - docker volume prune -f
```

**What goes.** The pass runs each `list`, and for every name that matches the kind's `name` whole it reads the number
and looks the task up in this crew's ledger. The name's thing is removed (`remove`, `{name}` put in) only when that task
is `done` or `dropped` and has been left alone for `after` or longer, counted from its closing or from its last
change, whichever is later. Everything else stays and is none of the pass's business:

- a name the pattern does not take, and a number no task here has;
- a task that is open or waiting, one closed lately, and a parked one (its things stay until it is done or dropped);
- a closed task that a task not long closed still needs: one that goes on with its work (it carries its checkpoint or
  result), one that reviews it or verifies its review (a reject opens it again), and under `auto_review` a done task
  whose review is yet to be made;
- everything named after a task, while a task file does not read: it may be the open task a name belongs to;
- a task that changed while the pass ran: it is read again right before its thing is removed.

zmina removes nothing itself; it only runs the crew file's commands.

**Names.** A list prints one name a line; blanks around it are dropped. A name is letters, digits and `. _ : @ + -`,
a letter or a digit first; a line with anything else (a space inside, a slash) is skipped, so a name goes into a
command line as it is. A list that prints over 1 MiB, or exits with something it started still printing, is not
trusted, and nothing of its kind goes; of a list with more than 5000 names the first 5000 are looked at.

**Patterns.** A pattern is taken only when every name it matches reads one way, and a crew file that breaks this is
refused at load, with the key: it begins with a letter, a digit or a `*`; `{task}` stands once; a character that is no
digit and no `*` is right before it and no digit follows it (a `*` between or not), so `t12` is T-12's, never T-1's; a
`*` stands before `{task}` or after it, not both (`*-t{task}-*` would read `stand-t12-t2` as two tasks'). Keep it narrow: `t{task}*` also takes `t2024-backup`
for T-2024's. When several crews share what the list shows (one Docker daemon), put the crew's name in the pattern
(`acme-db-t{task}`), or each removes the other's.

**The commands.** `remove` has to say `{name}`, and never right after a `$` or inside `${...}` (`${name}`,
`$STAND_{name}`), a string or a list alike: once the name is put in, a shell would read it as a variable of its own,
which is empty. It also gets `ZMINA_TASK`, `ZMINA_LEFTOVER` and `ZMINA_LEFTOVER_KIND` in its environment. A string runs under `/bin/sh -c`,
a list as it is, with `~` opened. Commands run in the crew file's directory with the ticker's environment (its PATH is
often shorter than a shell's: name a tool by its full path), each in a process group of its own under `timeout`. A key
the block does not know (`afer:`) refuses the file: skipped, it would leave a span at its default.

**A day of grace.** The ticker never acts on a block the day it first sees it. A block just written, changed in any
way, or put back after `cleanup: off` is only noted (`cleanup.json` next to the crew file), and its first pass comes
24 h later. That day is for
`zmina sys cleanup --dry-run`, which runs only the lists and says, a line a name, what would go (with the command) and
what stays and why. `zmina sys cleanup` runs a pass now, on your word, and the ticker's days count from it.

**The pass.** The beat only starts it (`zmina sys cleanup --beat`, a process of its own), so a prune that takes minutes
never holds a beat. It holds its own `cleanup.lock` and no state lock, is stamped before it works and when it is over
(a stamp that cannot be written, on a full disk, does not stop it: the lock file's time marks the pass instead, and
`zmina doctor` says the block was not noted), ends at a 30 min deadline and removes at most 100 leftovers; what it did
not reach waits for the next day. A command
that fails or times out is a problem line, kept in the stamp, and the rest still runs; `zmina doctor` warns with the
first one, and with a pass that began and did not finish. A signal ends a pass in good order: the command it is in is
killed with what it started. Each removal is a `cleanup-removed` event under its task (`zmina log --task T-12`), the
pass one `cleanup` event with the counts.

**On several nodes.** What a task leaves is on one machine, so `cleanup` is a key a node may set for itself
(`nodes.<node>.cleanup`, the whole block; `off` for a node that has nothing to clear). Each node judges by its own
ledger.
