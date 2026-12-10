package shift

// CommandSheet is the short command sheet every role but the dispatcher hears at boot, after its other rules: the dozen
// zmina commands a worker uses all day, one working line each, so it does not look them up (a role that reads the whole
// reference spends tens of thousands of characters on it each start). A line is a command, then " # ", then what it is
// for; the lines are the sheet's whole contract: TestCommandSheetParsesAgainstTheCommandTree runs each one through the
// real command tree, so a renamed command or flag fails the build here instead of misleading every role. What the other
// boot rules and the task packet already say is left out (todo add and answer, lessons, the packet's accept line).
// It is paid on every start of every role: at most CommandSheetMax characters.
const CommandSheet = "[zmina] Command sheet, one working line each (zmina <command> --help for the rest):\n" +
	"zmina task show T-n # what was asked, the note, the latest events\n" +
	"zmina task set T-n --note \"<done> · left: <left>\" # the milestone the next reader sees\n" +
	"zmina task set T-n waiting --on dispatcher # waits on a role or person; the state is a word, not --state\n" +
	"zmina task checkpoint T-n --file cp.json # save progress; without --file it prints the last one\n" +
	"zmina task result T-n --file result.json # the final report, the same JSON as a checkpoint\n" +
	"zmina task done T-n --note \"<what changed, how checked>\" # close it after the result: one id, the text is --note\n" +
	"zmina send dispatcher --when-idle --task T-n \"<one line>\" # a role key from zmina ls; one line, a long text goes in a file whose path you send\n" +
	"zmina ack S-n # a line handled; several ids in one call\n" +
	"zmina ls # who is up, idle, busy\n" +
	"zmina task ls --role <role> # a seat's open tasks\n" +
	"zmina log --task T-n --since 12h # what happened\n" +
	"zmina read path/file.go:Name # a file lean; path:10-40 lines, path#Heading a section\n" +
	"zmina grep '<regex>' dir -g '*.go' # hits by file and function; -i -F -c --max 8k, not -n or --include\n" +
	"zmina todo ls # what waits on the owner\n" +
	"Checkpoint and result JSON: every section your packet lists, strings only, no others (default: summary, done, " +
	"remaining, open_questions, artifacts, next_step)."

// CommandSheetMax is the most characters CommandSheet may take.
const CommandSheetMax = 1500
