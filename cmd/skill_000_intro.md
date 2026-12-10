# zmina — agent reference

zmina runs role sessions (a designer, a reviewer, developer seats, whatever the crew file names) as long-lived
Claude Code or Codex sessions, one tmux session each on its own tmux server (`tmux -L zmina`). One role is the
**dispatcher**: it never sleeps, routes tasks to roles, starts and stops them. The work lives in a **task ledger**
outside any session, and everything that happens goes to an **event log**.

**Reading this reference**: `zmina skill <topic>` prints one section (several at once: `zmina skill tasks todo`; a
word of a name finds it: `task` is Tasks); `zmina skill all | grep -n <word>` searches all of it (over 800k
characters, which no tool result holds: they are cut near 30k). A section too long for one result prints its start
and names its parts; a topic still over one result prints in pages (`zmina skill <topic> --page 2`). The dispatcher's
section: `zmina skill for-the-dispatcher`. The command line (help, names before a command, ids in words):
`zmina skill basics`.

