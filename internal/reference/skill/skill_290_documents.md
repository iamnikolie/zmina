## Documents — versioned reports for the owner

A report, a memo, a plan or a decision the owner reads is a **document**: Markdown kept in revisions, never
rewritten. A PDF is only a print of one revision; the document is the sequence. The owner reads the latest on the
cockpit (a phone fits), with what changed since he last read it marked, and gets a PDF when one is asked for. Files:
`<crew dir>/docs/<name>/revs/0001.json` (`~/.zmina/docs/…` for the main crew), `0002.json`, … (number, hash of the text and the revision before, title, the
whole Markdown, who saved it — role, session, task — when and a note) and `seen.json` (the revision the owner opened
last). A name is lower-case letters, digits and dashes, starting with a letter or digit, 64 at most (`acme-plan`, `acme-review`).

| Command | Does |
|---|---|
| `zmina doc save <name> --file <md>\|- [--base <rev>] [--note "<what changed>"] [--task T-n]` | a new revision; prints `acme-plan r2 3f2a9c1b0d4e · <title>` and the cockpit page. Once the document exists the save needs `--base`: the revision the text was written from (its number or a start of its hash). A base that is not the latest is refused with the latest's number and author: read it, merge, save again — so two roles never undo each other's text. Two saves from one base race for one number and the second is refused the same way. `--force` saves over the latest without a base. The same text as the latest saves nothing (`unchanged`). The task is the caller's one active task unless `--task` names one. |
| `zmina doc show <name> [--rev <rev>] [--raw]` | the Markdown of the latest revision (or `--rev`) under a line that names it and the `--base` to save the next one with; `--raw`: the text alone, to edit and save back. |
| `zmina doc ls [--task T-n]` | every document, the latest change first: name, revision, time, author, task, `unread` / `read` / `read r2` (the owner has opened an older one), title. |
| `zmina doc log <name>` / `doc diff <name> [<from> [<to>]]` | the revisions, newest first, `← read` at the one the owner read; a unified diff (default: the one before the latest, and the latest). |
| `zmina doc pdf [<name>] [--rev <rev>] [-o <out.pdf>] [--preview] [--preview-dir <dir>] [--html] [--file <md>]` | print a revision to a PDF (default `$TMPDIR/zmina-doc/<name>-r<n>.pdf`, the path printed). `--preview` draws every page as a PNG and one sheet of them all (pdftoppm or mutool), and the paths are printed: **look at the sheet and at every page before sending it**. `--file <md>` prints Markdown not saved (its footer says draft); `--html` writes the page as one HTML file with the fonts inside. |
| `zmina doc seen <name> [--rev <rev>]` | mark a revision read by the owner (the cockpit does when he opens the latest). |

**Printing.** The page is one design for every document, embedded in zmina with its fonts (Inter and JetBrains Mono,
OFL): A4, a running footer with the short title, the revision (`rev 3 · 3f2a9c1b0d4e · 2026-11-26`, `ред. 3` in a
Russian document) and the page count. It is printed by headless Chrome 131 or later (`$ZMINA_CHROME`, else
`google-chrome`, `chromium`, `chrome-headless-shell` … on the PATH, else the macOS app), else by WeasyPrint;
neither: the command says what to install. Chrome runs with its own empty profile in a temp dir, never the user's.

**The cockpit.** `zmina ui` serves `/doc/<crew>/` (the list; a dot marks a document changed since the owner last
opened it) and `/doc/<crew>/<name>` (the latest revision; `?rev=2` another, `?since=1` the changes against any
revision). Over the page a bar names every revision, the new ones marked, and links its PDF
(`/doc/<crew>/<name>/pdf?rev=3`). A PDF is kept in the temp dir under the hash of the whole page it prints (text,
document, revision, date, theme, styles), so it is printed once and two documents with one text never share it; a
print goes to a file of its own and takes that name only as a whole PDF, a second request waits for it, and a failed
print leaves nothing, so the next request prints again. The blocks new or changed since the revision the owner read
last are marked on the left, compared by the HTML they render to, byte for byte (a callout's title, a link's address
and title, a table's cells and every space the HTML keeps count, a Unicode space too; a change of the source that
renders the same is none), and the header from the front matter is one more block. The text a changed block or
header had and the blocks or header removed are folded in where they stood (`earlier text` / `removed`), and the bar
counts both. The ends both revisions share are matched first and the rest exactly while it fits a fixed budget, else
in order, so a document of thousands of blocks costs memory in proportion to its size; then the bar says `compared
roughly`, as the marks may be more than what changed. A page is made from one read of the revisions: one saved or
opened while it is made leaves it as of that read. Opening the latest marks it read (under a lock, so an older
revision opened at the same moment never moves the mark back) and the marks are gone.

**Docs on the board.** The board's **Docs** view (`#view=docs&doc=<crew>/<name>`) lists every document of this
machine's crews, newest first, under the organization chosen, a dot on the ones not read and their count on the tab
(`GET /api/docs`: crew, `say` — the crew as a command line names it, `acme office` — organization, name, title, latest
revision, author, time, the revision read, unread). The one picked is the page above, framed beside the list (only the
cockpit may frame it). The session beside it is told which document is open and which revision (`Open document: "…"
(zmina <crew> doc show <name>, revision 2 of 3)` in its `<owner-screen>`) and the text he selects in it; its head has a
chip that types `[doc <name> · <crew>] «title»`, and a row dragged onto the session types the same. The session reads
the document with `zmina <crew> doc show` and saves an edit as a new revision with `--base`, never `--force`.
The crew is `default` for `~/.zmina/crew.yaml`, else its directory's name. The pages are behind the cockpit's
sign-in, carry no script and load nothing from elsewhere.

**Writing one.** Start with front matter; it becomes the title block and the footer:

```markdown
---
kicker: For alex · acme              # small caps over the title
title: We break even in Q2            # the outcome, not the topic
subtitle: A bridge of $12.5K a month for at most six months.
meta: 26 November 2026 · from dev
short: Bridge · November              # the footer (default: the title)
lang: ru                              # the words zmina adds (default: guessed from the text)
orientation: landscape                # every page; one part: <!-- landscape --> … <!-- portrait -->
density: compact                      # tighter, for a page that must fit
theme: paper                          # the look (default: editorial)
accent: '#1f4fd1'                     # a hex colour in place of the theme's accent
---
```

Themes: `editorial` (ivory paper, serif headings, mono labels, one terracotta accent; the default), `paper` (white,
serif, filled tiles, blue), `swiss` (white, heavy sans, red), `night` (dark; prints dark too). A theme that is not
one is the default; an accent that is not a hex colour is left out. On a screen in dark mode the cockpit page turns
dark whatever the theme; the PDF keeps it.

Then lead with the answer — a `kpi` block or an `[!ASK]` callout — one idea per `##` section whose heading says
it, tables of at most six columns with one value a cell (a column of numbers aligns right by itself; a first cell
`Total` or `Итого` makes a bold row). Blocks, one item a line, cells split by `|`, a leading `!` marks the one that
matters:

| Block | Line | Draws |
|---|---|---|
| ```` ```kpi ```` | `!$12.5K \| a month \| from January` | tiles: big value, label, note (2–4) |
| ```` ```steps ```` | `Sign \| Q1 2027 \| what must be true` | numbered columns (2–5) |
| ```` ```bars ```` | `max=100`, then `!Label \| 94 \| 94%` | horizontal bars |
| ```` ```flow ```` | `# Chain`, then `signal -> !merge -> check` | cause → effect chains |
| ```` ```decide ```` | `do \| what \| why \| cost` (`do`, `later`, `skip`; `делаем`, `откладываем`, `скипаем`) | grouped tables with a tag and a count each |
| `> [!NOTE] Title` | `NOTE`, `TIP`, `WARNING`, `IMPORTANT`, `ASK` (`CAUTION` drawn as `WARNING`, `DECISION` as `ASK`) | callouts: a rule on the left in grey, green, amber, red; `ASK` a dark block |
| `<!-- pagebreak -->` | | a new page |

Other HTML in the Markdown is left out, and links that would run script are dropped. Nothing private to the crew
goes into a document for someone outside it: no file paths, ids or review history; keep their meaning in a line.
Send the owner the PDF (Talk shows a PDF under 8 MiB named by its path from the temp dir) together with the
document's name, so he can open the cockpit page and its later revisions.

