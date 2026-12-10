package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// overdueAfter is how old a todo item gets before it is shown as overdue.
const overdueAfter = 24 * time.Hour

// decidedKeep is how long a decided item stays on the list: an older one is not shown, and the next todo decided
// closes it (expireDecided).
const decidedKeep = 7 * 24 * time.Hour

// todoItem is one thing waiting on the owner: an ask (decision or check) or a task in state waiting; or, last, a
// decided item, which waits on nobody and is there for him to read.
type todoItem struct {
	// Crew is the crew's key on the ui page, which shows every crew's todo as one list.
	Crew string `json:"crew,omitempty"`
	ID   string `json:"id"`
	Kind string `json:"kind"` // decision | check | decided | waiting | later
	Text string `json:"text"`
	// Title is the item in a few words: the ask's title, the waiting task's headline.
	Title string `json:"title,omitempty"`
	// Project and URL are the task's, when the item is about one.
	Project string `json:"project,omitempty"`
	URL     string `json:"url,omitempty"`
	// Rec and Reason are a decision's recommendation; Note is a waiting task's note. A decided item has its Reason and
	// what the role did not do (Instead).
	Rec     string `json:"rec,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Instead string `json:"instead,omitempty"`
	// Options are the answers the asker offered (an ask's --option).
	Options []string `json:"options,omitempty"`
	Note    string   `json:"note,omitempty"`
	Role    string   `json:"role,omitempty"`
	Task    string   `json:"task,omitempty"`
	Blocks  string   `json:"blocks,omitempty"`
	// Work is the work (W-<n>) an ask is about.
	Work string `json:"work,omitempty"`
	// Entered: an ask added from a session of another crew (asks.Ask.Entered).
	Entered string `json:"entered,omitempty"`
	// Security: an ask about security (todo add --security).
	Security bool `json:"security,omitempty"`
	// Decide: an ask of the class decide (todo add --decide, or about security), which goes to the owner at once and
	// never lapses; every other ask is a look, for his digest. Lapses is when a look lapses unanswered (crew ask_shelf).
	Decide bool      `json:"decide,omitempty"`
	Lapses time.Time `json:"lapses,omitzero"`
	// Until is when the asker wants it answered by (todo add --until); zero when it gave no time.
	Until time.Time `json:"until,omitzero"`
	// Holds is set on the ui page: something stands until the owner answers (a waiting task, a blocking ask).
	Holds   bool      `json:"holds,omitempty"`
	Created time.Time `json:"created"`
	Overdue bool      `json:"overdue,omitempty"`
	// Plain is an ask said for the owner (zmina plain), set on the ui page.
	Plain *plain.Entry `json:"plain,omitempty"`
	// Pushed is when it last went through the notify command (see pushTick).
	Pushed time.Time `json:"pushed,omitzero"`
	// byAlarm: an ask a reminder made when it rang (its push went with the reminder).
	byAlarm bool
	// class is the ask's class as plugins are told it (classOf): decide, look, or none.
	class string
	// named is the title someone gave it (an ask's --title, a task's title), never one made from its text: the only
	// words of it a push sends.
	named string
	// action is an ask's crew push (todo add --action): a plugin allowed it is told its diff and the sum of its yes.
	action *asks.Action
}

// decided reports whether the item is a decided one: a role took the decision itself, and nothing waits on the owner.
func (it todoItem) decided() bool { return it.Kind == string(asks.Decided) }

// todo is what waits on the owner, in the order it is shown: blocking first, then overdue, then the rest, oldest
// first inside each group, and last the decided items (never overdue, never blocking), newest first. A waiting task
// blocks only while its role is up and idle (held up by it, not busy elsewhere or down); an ask blocks when it says
// so. A decided item older than decidedKeep is left out. Files that do not read, and a store that does not, are returned
// as problems: the list is then not all there is. An ask addressed to a role (a worker's question to its lead) is not on it.
func todo(c *crew.Crew, now time.Time, views []shift.View) ([]todoItem, []string) {
	return todoFor(c, now, views, "", false)
}

// todoFor is todo for whom the asks are addressed to: "" is the owner (todo), a role is that role's list, which holds only the
// asks addressed to it (no waiting task, no parked item: those are the owner's). withHidden: the decided items a shadow rule keeps off
// the list too (shadowHidden).
func todoFor(c *crew.Crew, now time.Time, views []shift.View, to string, withHidden bool) ([]todoItem, []string) {
	idle := map[string]bool{}
	for _, v := range views {
		idle[v.Role] = v.State == shift.PresenceUp && v.Status == "idle"
	}

	var (
		items    []todoItem
		problems []string
	)

	all, p, err := askStore(c).Scan()
	problems = append(problems, p...)

	if err != nil {
		problems = append(problems, err.Error())
	}

	// An ask about a task is that task's question: the task's waiting item folds into it, never shows twice.
	asked := map[string]int{}
	// A decided item about a task is no question: it only takes the task's project and link.
	decidedAbout := map[string][]int{}

	for _, a := range all {
		if a.Addressee() != to {
			continue
		}

		if a.Kind == asks.Decided {
			if a.Open() && now.Sub(a.Created) <= decidedKeep && (withHidden || !rulework.ShadowHidden(c, a, now)) {
				if a.Task != "" {
					decidedAbout[a.Task] = append(decidedAbout[a.Task], len(items))
				}

				items = append(items, todoItem{ID: a.ID, Kind: string(a.Kind), Text: a.Text, Title: a.Title, Reason: a.Reason,
					Instead: a.Instead, Role: a.Role, Task: a.Task, Project: a.Project, Created: a.Created, Entered: a.Entered, named: a.Title})
			}

			continue
		}

		if a.Open() {
			if a.Task != "" {
				asked[a.Task] = len(items)
			}

			it := todoItem{ID: a.ID, Kind: string(a.Kind), Text: a.Text, Title: a.Title, Rec: a.Rec,
				Reason: a.Reason, Options: a.Options, Role: a.Role, Task: a.Task, Blocks: a.Blocks, Work: a.Work, Project: a.Project, Created: a.Created,
				Security: a.Security, Decide: a.Decides(), byAlarm: a.By == "alarm", named: a.Title, class: classOf(a), action: a.Action,
				Entered: a.Entered, Until: a.Until}
			if lapses(a, c) {
				it.Lapses = a.ShelfStart().Add(c.AskShelfD())
			}

			items = append(items, it)
		}
	}

	if to != "" {
		return overdueSorted(items, now), problems
	}

	tasks, p, err := taskStore(c).Scan()
	problems = append(problems, p...)

	if err != nil {
		problems = append(problems, err.Error())
	}

	for _, t := range tasks {
		if i, ok := asked[t.ID]; ok {
			items[i].Project, items[i].URL = cmp.Or(items[i].Project, t.Where()), t.URL
		}

		for _, i := range decidedAbout[t.ID] {
			items[i].Project, items[i].URL = cmp.Or(items[i].Project, t.Where()), t.URL
		}

		// A task that waits on someone else is not the owner's to answer; one that names the owner is.
		if t.State != task.Waiting || c.OnOthers(t.On) || t.Answered.After(t.Updated) || t.Ignored.After(t.Updated) {
			continue
		}

		if i, ok := asked[t.ID]; ok {
			// The ask carries the question; the task adds its note and holds its role up the same way.
			if items[i].Note == "" {
				items[i].Note = t.Note
			}

			if items[i].Blocks == "" && idle[t.Role] {
				items[i].Blocks = t.Role
			}

			continue
		}

		it := todoItem{ID: t.ID, Kind: "waiting", Text: t.Asked, Title: t.Headline(), Note: t.Note, Role: t.Role,
			Task: t.ID, Project: t.Where(), URL: t.URL, Created: t.Updated, named: t.Title}
		if idle[t.Role] {
			it.Blocks = t.Role
		}

		items = append(items, it)
	}

	// A parked item its alarm brought back (later add --until) is the owner's again until it is dealt with.
	parked, p, err := laterStore(c).Scan()
	problems = append(problems, p...)

	if err != nil {
		problems = append(problems, err.Error())
	}

	for _, it := range parked {
		if it.Open() && !it.Back.IsZero() {
			items = append(items, todoItem{ID: it.ID, Kind: "later", Text: it.Text, Title: it.Text, Note: it.Note,
				Created: it.Back})
		}
	}

	return overdueSorted(items, now), problems
}

// overdueSorted marks what is overdue and puts the items in the todo's order.
func overdueSorted(items []todoItem, now time.Time) []todoItem {
	for i := range items {
		items[i].Overdue = !items[i].decided() && now.Sub(items[i].Created) >= overdueAfter
	}

	sortTodo(items)

	return items
}

// classOf is an ask's class as the plugins are told it: decide, look, or none for an unclassed ask (from an older
// zmina, or made by zmina itself), which goes to them as every item went before the classes.
func classOf(a asks.Ask) string {
	switch {
	case a.Decides():
		return string(asks.Decide)
	case a.Looks():
		return string(asks.Look)
	}

	return ""
}

// sortTodo puts blocking items first, then the decides (security first among them), then overdue ones, then the rest;
// inside each group by kind (a decision, a task that waits on the owner, a check, a parked item back), then oldest first. The decided
// items are the last group, newest first.
func sortTodo(items []todoItem) {
	group := func(it todoItem) int {
		switch {
		case it.decided():
			return 4
		case it.Blocks != "":
			return 0
		case it.Security || it.Decide:
			return 1
		case it.Overdue:
			return 2
		}

		return 3
	}

	rank := map[string]int{string(asks.Decision): 0, "waiting": 1, string(asks.Check): 2, "later": 3}

	sort.SliceStable(items, func(i, j int) bool {
		gi, gj := group(items[i]), group(items[j])
		if gi != gj {
			return gi < gj
		}

		if gi == 4 {
			return items[i].Created.After(items[j].Created)
		}

		if si, sj := items[i].Security, items[j].Security; si != sj {
			return si
		}

		if ki, kj := rank[items[i].Kind], rank[items[j].Kind]; ki != kj {
			return ki < kj
		}

		return items[i].Created.Before(items[j].Created)
	})
}

func askStore(c *crew.Crew) *asks.Store {
	return &asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}
}

// recommendIsRec lets --recommend stand for --rec.
func recommendIsRec(_ *pflag.FlagSet, name string) pflag.NormalizedName {
	if name == "recommend" {
		name = "rec"
	}

	return pflag.NormalizedName(name)
}

// cleanOptions is the options an ask is given: each trimmed to one line, none empty, no more than a phone can show.
func cleanOptions(in []string) ([]string, error) {
	var out []string

	for _, o := range in {
		if o = oneLine(o); o != "" {
			out = append(out, o)
		}
	}

	if len(out) > plugin.OptionsMax {
		return nil, fmt.Errorf("at most %d options", plugin.OptionsMax)
	}

	return out, nil
}

func (a *app) todoCommand() *cobra.Command {
	var (
		asJSON, full, all bool
		to                string
	)

	c := &cobra.Command{
		Use:   "todo",
		Short: "What waits on the owner: the dispatcher's asks (decisions, checks) and tasks in state waiting; without a command: the list, as todo ls",
		Args:  noSubcommand,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 { // help, the one word noSubcommand lets by
				return cmd.Help()
			}

			return a.todoList(asJSON, full, all, to)
		},
	}

	todoListFlags(c, &asJSON, &full, &all, &to)

	c.AddCommand(a.todoAddCommand(), a.todoDecidedCommand(), a.todoLsCommand(), a.todoEditCommand(), a.todoAnswerCommand("yes"),
		a.todoAnswerCommand("done"), a.todoAnswerCommand("answer"), a.todoAnswerCommand("park"),
		a.todoAnswerCommand("ignore"), a.todoLiftCommand())

	return c
}

// noSubcommand is the Args of a command that runs on its own and has commands under it: a word after it is no
// command of its, refused as cobra refuses one at the top, with the commands meant (cobra checks only the root so).
// help alone is let by: its run prints the help, as zmina help does at the top.
func noSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		return nil
	}

	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())

	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra's default, which it sets only on the way to the root's suggestions
	}

	if meant := cmd.SuggestionsFor(args[0]); len(meant) > 0 {
		msg += "\n\nDid you mean this?\n"
		for _, m := range meant {
			msg += "\t" + m + "\n"
		}
	}

	return errors.New(msg)
}

// refuseStrayWords gives every command under root that only groups others (no run of its own) noSubcommand: a word after it
// that is none of its commands is refused, exit 1, with the commands meant, where cobra printed the help and exited 0; with
// no word, or help, it prints its help as before.
func refuseStrayWords(root *cobra.Command) {
	for _, c := range root.Commands() {
		if c.HasSubCommands() && c.Run == nil && c.RunE == nil && c.Args == nil {
			c.Args = noSubcommand
			c.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
		}

		refuseStrayWords(c)
	}
}

func (a *app) todoAddCommand() *cobra.Command {
	var ask asks.Ask

	var (
		kind, action, until, ruleKind, draft string
		decide                               bool
	)

	c := &cobra.Command{
		Use: "add <text...> | add [--rule crew-sync] --action crew-push <node> | add --rule accept|seat --task T-n [<text...>] | " +
			"add --rule criteria:<kind> --draft <path> [--task T-n] [<text...>]",
		Short: "Ask the owner: a decision (--rec, --reason) or a check; prints its id (A-3)",
		Args: func(cmd *cobra.Command, args []string) error {
			// A typed question has words of its own when it is given none.
			if cmd.Flags().Changed("rule") {
				return nil
			}

			return cobra.MinimumNArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			opts, err := cleanOptions(ask.Options)
			if err != nil {
				return err
			}

			ask.Options = opts

			if draft != "" && (ruleKind == "" || action != "") {
				return errors.New("--draft goes with --rule criteria:<kind>")
			}

			if action != "" {
				if ruleKind != "" && ruleKind != rule.KindCrewSync {
					return fmt.Errorf("--rule %s is not a crew push: --action takes --rule crew-sync alone", ruleKind)
				}

				return a.todoAddAction(cmd.Context(), action, args, ask, ruleKind != "", cmd.Flags().Changed)
			}

			if ruleKind != "" && ask.Task != "" {
				ask.Task = task.Normalize(ask.Task)
			}

			// A question with answers to pick from is a decision, with or without a recommendation among them.
			if kind == "" && len(opts) > 0 {
				kind = string(asks.Decision)
			}

			// A typed question is a decision with a recommendation, its words and recommendation zmina's when it is given none; the
			// kind's rule runs in the mode the crew file gives it (ruleAsk), or not at all when off.
			var ruleSaid string

			if ruleKind != "" {
				cf, err := crew.Load(a.crewPath())
				if err != nil {
					return err
				}

				if ruleSaid, err = rulework.RuleAsk(cf, ruleKind, &ask, len(args) == 0, draft); err != nil {
					return err
				}

				if len(args) == 0 {
					args = []string{ask.Text}
				}

				kind = string(asks.Decision)
			}

			k, err := asks.ParseKind(kind, ask.Rec)
			if err != nil {
				return err
			}

			if k == asks.Decided {
				return errors.New("a decided item is recorded with zmina todo decided, which asks for its reason")
			}

			// Every ask zmina todo add makes has its class written: an ask with none is one from before the classes,
			// which never lapses.
			ask.Kind, ask.Text, ask.Class = k, strings.Join(args, " "), asks.Look
			if decide || ask.Security {
				ask.Class = asks.Decide
			}

			if ask.Task != "" {
				ask.Task = task.Normalize(ask.Task)
			}

			return a.withState(func(s *shift.Shift) error {
				if err := a.askWork(s, &ask); err != nil {
					return err
				}

				if cmd.Flags().Changed("until") {
					at, err := askUntil(until, s.Now(), s.Clock())
					if err != nil {
						return err
					}

					ask.Until = at
				}

				// Who asks is who runs the command: a shared Codex seat's tools carry no $ZMINA_ROLE, and the shift knows them by their thread.
				ask.By, ask.Entered = s.By, s.Entered
				if ask.Role == "" {
					ask.Role = ask.By
				}

				// A worker asks its lead, who answers or lifts it to the owner; a question about security goes to the owner at once,
				// the lead told. A lead on another node is sent the question as a line; it stays here, addressed to it.
				lead := leadOf(s, ask.Role)

				var far *acrossFrom
				if lead == "" {
					lead, far = a.farLead(s, ask.Role)
				}

				if lead != "" && !ask.Security {
					ask.To = lead
				}

				// A question a role's session puts to the owner spends that role's ask_budget, whatever role --from names; past it a
				// look is refused (todo_budget.go). A question to its lead, a typed one and the owner's hand's do not.
				var budgetSaid string

				if ask.To == "" && ruleKind == "" && ask.Entered == "" {
					said, err := budgetAsk(s, &ask)
					if err != nil {
						return err
					}

					budgetSaid = said
				}

				added, err := askStore(s.Crew).Add(ask, s.Now())
				if err != nil {
					return err
				}

				s.Log(added.Role, "asked", added.Task, added.ID+" "+string(added.Kind)+": "+added.Text)
				fmt.Fprintln(a.out, added.ID)

				if ruleSaid != "" {
					fmt.Fprintln(a.err, "zmina:", ruleSaid)
				}

				if budgetSaid != "" {
					fmt.Fprintln(a.err, "zmina:", budgetSaid)
				}

				switch {
				case far != nil:
					fmt.Fprintln(a.err, "zmina:", a.tellFarLead(s, far, lead, added))
				case lead != "":
					if said := tellLead(s, lead, added); said != "" {
						fmt.Fprintln(a.err, "zmina:", said)
					}
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&kind, "kind", "", "decision or check (default: decision with --rec, else check)")
	c.Flags().StringVar(&ask.Role, "from", "", "the role that asks (default $ZMINA_ROLE, else hand)")
	c.Flags().StringVar(&ask.Task, "task", "", "the task it is about")
	c.Flags().StringVar(&ask.Work, "work", "", "the work it is about (W-<n>, or <node>/<crew>/W-<n> of another node, taken as written; default: the work of --task, when it has one): it waits on you until answered")
	c.Flags().StringVar(&ask.Rec, "rec", "", "the recommended answer: yes takes it (also --recommend)")
	c.Flags().StringArrayVar(&ask.Options, "option", nil, "an answer the owner can pick, in a few words (repeat it for each; a phone shows them as buttons)")
	c.Flags().SetNormalizeFunc(recommendIsRec)
	c.Flags().StringVar(&ask.Reason, "reason", "", "why, in one line")
	c.Flags().StringVar(&ask.Blocks, "blocks", "", "the role it holds up until answered")
	c.Flags().BoolVar(&ask.Security, "security", false, "a question about security (a secret in the open, a leak, access): a decide, first after what blocks")
	c.Flags().BoolVar(&decide, "decide", false, "a question only the owner may settle, now (cannot be taken back, security, money, keys or access, leaves the crew): it reaches him at once and never lapses; without it the ask waits for his digest and lapses after the crew's ask_shelf")
	c.Flags().StringVar(&ask.Title, "title", "", "the ask in a few plain words (the page shows it, the text on expand)")
	c.Flags().StringVar(&ask.Project, "project", "", "the project it is for (default: its --task's)")
	c.Flags().StringVar(&until, "until", "", "when you want it answered by: HH:MM (the next such time at least 2h ahead, on the crew's clock) or a span (6h, 90m, 2d)")
	c.Flags().StringVar(&action, "action", "", "crew-push: ask the owner to push this crew's file to the node named; zmina reads both files and builds the ask itself")
	c.Flags().StringVar(&ruleKind, "rule", "", "accept or seat: a typed question about --task (accept: its reviewed work into local main; seat: one more instance of its role, queued at a busy one); crew-sync, with --action crew-push: the push; criteria:<kind>, with --draft: accept the draft by the owner's criteria; zmina gathers the facts and runs the rule as the crew file's rules: says (shadow: measured only; on, set by the owner's hand: a yes takes it)")
	c.Flags().StringVar(&draft, "draft", "", "with --rule criteria:<kind>: the draft you wrote, held to the kind's criteria by a checker of the other model family; the ask open marks it a draft")

	return c
}

// untilLead is how far ahead an --until given as a time of day must be: one sooner is the next day's.
const untilLead = 2 * time.Hour

// askUntil reads todo add --until as an absolute time: HH:MM is the next such time on the crew's clock at least untilLead
// ahead; anything else is a span (6h, 90m, 2d, also +6h), read as an alarm's +6h is.
func askUntil(text string, now time.Time, c alarm.Clock) (time.Time, error) {
	bad := fmt.Errorf("--until %q: HH:MM (the next such time at least 2h ahead) or a span (6h, 90m, 2d)", text)

	words := strings.Fields(text)
	if len(words) != 1 {
		return time.Time{}, bad
	}

	if strings.Contains(words[0], ":") {
		at, ok := nextClock(words[0], now, c.Loc)
		if !ok {
			return time.Time{}, bad
		}

		return at, nil
	}

	at, err := alarm.When("+"+strings.TrimPrefix(words[0], "+"), now, c)
	if err != nil {
		return time.Time{}, bad
	}

	return at, nil
}

// nextClock is the earliest moment at least untilLead after now whose wall clock in loc (nil: this machine's) reads clock
// (HH:MM or H:MM). A day whose clock skips that time (a DST gap) has none; one whose clock reads it twice (a DST fold)
// has both, each taken on its own.
func nextClock(clock string, now time.Time, loc *time.Location) (time.Time, bool) {
	hm, err := time.Parse("15:04", clock)
	if err != nil {
		if hm, err = time.Parse("3:04", clock); err != nil {
			return time.Time{}, false
		}
	}

	if loc == nil {
		loc = time.Local
	}

	earliest := now.Add(untilLead)
	local := now.In(loc)

	// time.Date picks one reading of a wall clock; the moments around it (no zone moves its clock by more than a few
	// hours) find a fold's other one, and a gap's is none of them.
	const step, reach = 15 * time.Minute, 4 * time.Hour

	// The days are counted on the calendar alone: the current wall time a day on can fall into a gap at midnight and
	// read as the day before.
	y0, m0, d0 := local.Date()

	for d := range 4 {
		y, m, day := time.Date(y0, m0, d0+d, 12, 0, 0, 0, time.UTC).Date()
		guess := time.Date(y, m, day, hm.Hour(), hm.Minute(), 0, 0, loc)

		for off := -reach; off <= reach; off += step {
			t := guess.Add(off)
			ty, tm, td := t.In(loc).Date()

			if ty == y && tm == m && td == day && t.In(loc).Hour() == hm.Hour() && t.In(loc).Minute() == hm.Minute() &&
				!t.Before(earliest) {
				return t, true
			}
		}
	}

	return time.Time{}, false
}

// untilClause is an ask's --until as todo ls says it: the time alone on today's date, else its weekday too.
func untilClause(until, now time.Time, loc *time.Location) string {
	until, now = until.In(loc), now.In(loc)
	if until.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return "until " + until.Format("15:04")
	}

	return "until " + until.Format("Mon 15:04")
}

// todoDecidedCommand records a decision the role took on its own recommendation instead of waiting for the owner, for him
// to review afterwards. It is never blocking and has no recommendation or answers to pick from.
func (a *app) todoDecidedCommand() *cobra.Command {
	var ask asks.Ask

	var ruleKind, draft, branch, repo, filedFrom string

	c := &cobra.Command{
		Use: "decided <text...> --reason \"<why>\" [--instead \"<what was not done>\"] [--rule accept|seat --task T-n] " +
			"[--rule accept --branch <branch> [--repo <dir>]] [--rule criteria:<kind> --draft <path>]",
		Short: "Record what you decided instead of waiting, for the owner to review afterwards; prints its id (A-3)",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("rule") {
				return nil
			}

			return cobra.MinimumNArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(ask.Reason) == "" {
				return errors.New("a decision needs its reason: --reason \"<why>\"")
			}

			ask.Kind, ask.Text = asks.Decided, strings.Join(args, " ")

			if ask.Task != "" {
				ask.Task = task.Normalize(ask.Task)
			}

			// A typed decision: the role took it, and the kind's rule is compared with it in shadow.
			var ruleSaid string

			switch {
			case branch != "" && ruleKind != rule.KindAccept:
				return errBranchForm
			case branch != "" && ask.Task != "":
				return errors.New("--branch is about a branch, not a task: --task names nothing for it, give one or the other")
			case repo != "" && branch == "":
				return errors.New("--repo goes with --branch")
			}

			if ruleKind != "" {
				cf, err := crew.Load(a.crewPath())
				if err != nil {
					return err
				}

				if branch != "" {
					// The branch's head and main, read now by zmina: never the role's words.
					if ask.Rule, filedFrom, err = batchRule(cf, repo, branch); err != nil {
						return err
					}
				}

				if ruleSaid, err = rulework.RuleAsk(cf, ruleKind, &ask, len(args) == 0, draft); err != nil {
					return err
				}
			} else if draft != "" {
				return errors.New("--draft goes with --rule criteria:<kind>")
			}

			return a.withState(func(s *shift.Shift) error {
				ask.By, ask.Entered = s.By, s.Entered
				if ask.Role == "" {
					ask.Role = ask.By
				}

				expireDecided(s)

				// A batch item keeps what it is about as zmina reads it now, under the lock: what the rule will judge.
				var unstored string

				if r := ask.Rule; r != nil && r.Branch != "" {
					var why string
					if r.Snapshot, why = snapshotBatch(cmd.Context(), s, a.ruleEnv(s.Crew), *r, filedFrom); r.Snapshot == nil {
						unstored = "nothing stored: the rule will say owner (" + why + ")"
					}
				}

				added, err := askStore(s.Crew).Add(ask, s.Now())
				if err != nil {
					return err
				}

				s.Log(added.Role, "decided", added.Task, added.ID+": "+added.Text)
				fmt.Fprintln(a.out, added.ID)

				for _, line := range []string{ruleSaid, unstored} {
					if line != "" {
						fmt.Fprintln(a.err, "zmina:", line)
					}
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&ask.Reason, "reason", "", "why you took it, in one line (required)")
	c.Flags().StringVar(&ask.Instead, "instead", "", "what you did not do")
	c.Flags().StringVar(&ask.Title, "title", "", "the decision in a few plain words (the page shows it, the text on expand)")
	c.Flags().StringVar(&ruleKind, "rule", "", "accept or seat: a typed decision about --task (you took its reviewed work into local main; you added an instance of its role); criteria:<kind>, with --draft: you accepted the draft; zmina gathers the facts and compares the rule with it in shadow, as the crew file's rules: says")
	c.Flags().StringVar(&draft, "draft", "", "with --rule criteria:<kind>: the draft you accepted")
	c.Flags().StringVar(&branch, "branch", "", "with --rule accept: you take this integration branch into local main, a batch "+
		"(zmina reads its head and main now; file it before the merge)")
	c.Flags().StringVar(&repo, "repo", "", "with --branch: its repository (default: the current directory's)")
	c.Flags().StringVar(&ask.Role, "from", "", "the role that decided (default $ZMINA_ROLE, else hand)")
	c.Flags().StringVar(&ask.Task, "task", "", "the task it is about")
	c.Flags().StringVar(&ask.Project, "project", "", "the project it is for (default: its --task's)")

	return c
}

// todoBeat keeps the owner's todo from holding what is over, each beat: the decided items the list stopped showing
// (expireDecided), so none stays open and unseen until the next todo decided, and the checks whose parked items are all
// closed (closeTwins). It takes the state lock only when there is one to close.
func (a *app) todoBeat(now time.Time) {
	var c *crew.Crew

	if a.readState(func(s *shift.Shift) error { c = s.Crew; return nil }) != nil {
		return
	}

	all, _, _ := askStore(c).Scan()
	parked := laterStates(c)

	if !slices.ContainsFunc(all, func(it asks.Ask) bool {
		return decidedExpired(it, now) || twinClosed(it, parked) != "" || lapsed(it, c, now) || lapseOwed(it) ||
			staleLessonQuestion(it) || untilPassed(it, now)
	}) {
		return
	}

	_ = a.withState(func(s *shift.Shift) error {
		expireDecided(s)
		closeTwins(s)
		moveLessonQuestions(s)
		passUntil(s)
		lapseAsks(s)

		return nil
	})
}

// parkedRef is a parked item named in a text.
var parkedRef = regexp.MustCompile(`\bL-[0-9]+\b`)

// laterStates is the state of every parked item that reads, by id.
func laterStates(c *crew.Crew) map[string]later.Item {
	items, _, _ := laterStore(c).Scan()

	out := make(map[string]later.Item, len(items))
	for _, it := range items {
		out[it.ID] = it
	}

	return out
}

// twinClosed says how the parked items an open check names (its title, else its text: a reminder about L-26) were closed,
// when every one of them was, or "" while one is open, does not read or the check names none: the check stood for them,
// and is over with them.
func twinClosed(a asks.Ask, parked map[string]later.Item) string {
	if a.Kind != asks.Check || !a.Open() {
		return ""
	}

	refs := parkedRef.FindAllString(cmp.Or(a.Title, a.Text), -1)
	if len(refs) == 0 {
		return ""
	}

	var how []string

	for _, id := range slices.Compact(slices.Sorted(slices.Values(refs))) {
		it, ok := parked[id]
		if !ok || it.Open() {
			return ""
		}

		how = append(how, id+" "+laterState(it))
	}

	return strings.Join(how, ", ")
}

// closeTwins closes each open check whose parked items are all closed (twinClosed): done, by zmina, with how they
// closed in the answer, one twin-closed event for each. The caller holds the state lock.
func closeTwins(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	parked := laterStates(s.Crew)

	for _, a := range all {
		how := twinClosed(a, parked)
		if how == "" {
			continue
		}

		if _, err := store.Close(a.ID, asks.Done, how+"; zmina closed it", s.Now()); err == nil {
			s.Log(a.Role, "twin-closed", a.Task, a.ID+": "+how)
		}
	}
}

// staleLessonQuestion reports whether an ask is a lessons run's questions as an earlier build put them on the owner's
// todo: made by the ticker, a check, with that title. The questions are the dispatcher's now.
func staleLessonQuestion(a asks.Ask) bool {
	return a.Open() && a.By == "ticker" && a.Kind == asks.Check && a.Title == lesson.QuestionsTitle
}

// moveLessonQuestions hands each such todo to the dispatcher, its questions whole in the note, and closes it as done
// by zmina with why in the answer; the plugins told of it hear it closed. One whose note could not be queued stays, for
// the next beat. The caller holds the state lock.
func moveLessonQuestions(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()

	for _, a := range all {
		if !staleLessonQuestion(a) {
			continue
		}

		if _, err := s.Note("ticker", lesson.QuestionsNote(a.ID+", from the owner's todo: "+a.Text), false); err != nil {
			continue
		}

		if _, err := store.Close(a.ID, asks.Done, lesson.QuestionsMoved, s.Now()); err != nil {
			continue
		}

		s.Log("ticker", "lessons-asked", "", a.ID+": "+lesson.QuestionsMoved)
	}
}

// lapses reports whether an ask lapses when it is left unanswered: an open decision or check written as a look, not a
// reminder that rang (the owner set it himself), in a crew with an ask_shelf. An unclassed ask (from an older zmina, or
// one zmina made itself) never does: it may be what must not be taken by default. Nor does a decision with an Until: its
// own time decides (passUntil), never the shelf.
func lapses(a asks.Ask, c *crew.Crew) bool {
	return a.Open() && (a.Kind == asks.Decision || a.Kind == asks.Check) && a.Looks() && a.By != "alarm" &&
		!untilGoverned(a) && c.AskShelfD() > 0
}

// lapsed reports whether an ask that lapses has waited past the crew's ask_shelf since it became a look.
func lapsed(a asks.Ask, c *crew.Crew, now time.Time) bool {
	return lapses(a, c) && now.Sub(a.ShelfStart()) >= c.AskShelfD()
}

// lapseAsks closes the looks the owner left unanswered past the crew's ask_shelf: a decision with a recommendation takes
// it (yes), any other closes as set aside (ignored); the answer says it lapsed, and the dispatcher hears it as it hears
// an answer, from zmina ("A-3 · lapsed, recommendation taken: <rec> — <text>"), to act on as on his. A waiting task
// the ask was about leaves the owner's todo either way, as by his answer or his ignore: its turn is the dispatcher's,
// who heard the note; nothing says the work was done. The plugins told of it hear it closed. The caller holds the state
// lock; an ask that cannot be closed stays, for the next beat.
//
// The close and what it owes (the task settled, the note) are written together, in the ask's file (Lapse), and done
// by settleLapses: a note the dispatcher's full queue refused, or a task that did not write, is tried again each beat
// until it is done, though the ask is closed.
func lapseAsks(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	span := age(s.Crew.AskShelfD())

	for _, a := range all {
		if !lapsed(a, s.Crew, s.Now()) {
			continue
		}

		st, answer, note := asks.Ignored, "lapsed after "+span+" unanswered", a.ID+" · lapsed after "+span+" unanswered"
		if a.Kind == asks.Decision && a.Rec != "" {
			st, answer = asks.Yes, "lapsed after "+span+" unanswered: the recommendation is taken"
			note = a.ID + " · lapsed after " + span + ", recommendation taken: " + a.Rec
		}

		note += " — " + clip(a.Text, 120) + leadsAsk(a)

		l := asks.Lapse{Note: note, Task: a.Task, Yes: st == asks.Yes, At: s.Now()}
		if _, err := store.CloseLapsed(a.ID, st, answer, l, s.Now()); err != nil {
			s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

			continue
		}

		s.Log("zmina", "lapsed", a.Task, note)
	}

	settleLapses(s)
}

// leadsAsk is what a lapse's note for the dispatcher adds for a worker's question to its lead (To): whose it was, so the note
// reaches the lead through the dispatcher; nothing for the owner's.
func leadsAsk(a asks.Ask) string {
	if to := a.Addressee(); to != "" {
		return " (" + or(a.Role, "a worker") + "'s question to its lead " + to + ", which left it unanswered)"
	}

	return ""
}

// lapseOwed reports whether a closed ask still owes what its lapse did: a task to settle or a note to tell.
func lapseOwed(a asks.Ask) bool { return a.Lapse != nil }

// settleLapses does what each lapsed ask still owes: its waiting task settled (answered for a recommendation taken, set
// aside otherwise; a task gone, or no longer waiting, has nothing to settle) and the dispatcher's note queued. What is done
// is marked in the ask's file, the rest stays for the next beat; once both are done the mark goes. A note is marked only
// once state.json holds it (tellLapse); one the dispatcher has but the ask did not mark is marked the next beat, not
// queued again. The caller holds the state lock.
func settleLapses(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	tasks := taskStore(s.Crew)

	for _, a := range all {
		if !lapseOwed(a) {
			continue
		}

		l := *a.Lapse
		if !l.TaskDone {
			l.TaskDone = settleLapsedTask(s, tasks, l)
		}

		if !l.NoteDone {
			l.NoteDone = tellLapse(s, a.ID, l)
		}

		if l.Asker != "" && !l.AskerDone {
			l.AskerDone = tellLapsedAsker(s, a, l)
		}

		if l == *a.Lapse {
			continue
		}

		a.Lapse = &l
		if l.TaskDone && l.NoteDone && (l.Asker == "" || l.AskerDone) {
			a.Lapse = nil
		}

		if err := store.Put(a); err != nil {
			s.Log("zmina", "lapse-failed", l.Task, a.ID+": "+err.Error())
		}
	}
}

// tellLapse queues a lapsed ask's note for the dispatcher and reports whether it is told: committed in state.json, so
// the ask's file may stop owing it. A note queued in memory only is not told: a state that then fails to save, or a
// crash before it does, would lose it with the debt already cleared. A note the dispatcher already has (it waits in his
// queue, or was delivered and waits for his ack) is told: one committed before a crash kept its mark from the ask's file
// is not queued twice.
func tellLapse(s *shift.Shift, id string, l asks.Lapse) bool {
	if s.Noted("zmina", l.Note) {
		return lapseSaved(s, l.Task, id)
	}

	if _, err := s.Note("zmina", l.Note, false); err != nil {
		s.Log("zmina", "lapse-note-waits", l.Task, id+": "+err.Error())

		return false
	}

	return lapseSaved(s, l.Task, id)
}

// lapseSaved saves the state a lapse's line was queued in and reports whether it is saved: a line queued in memory only is
// not told yet.
func lapseSaved(s *shift.Shift, taskID, id string) bool {
	if s.Flush == nil {
		return false
	}

	if err := s.Flush(); err != nil {
		s.Log("zmina", "lapse-note-waits", taskID, id+": the line is not saved yet: "+err.Error())

		return false
	}

	return true
}

// tellLapsedAsker queues a lapse's line for the role that asked (tellLapse for the dispatcher's note) and reports whether
// it is told: saved in state.json, queued now or there already (queued, or delivered and waiting for its ack), or the role
// is gone from the crew file.
func tellLapsedAsker(s *shift.Shift, a asks.Ask, l asks.Lapse) bool {
	if _, err := s.Role(l.Asker); err != nil {
		return true
	}

	if slices.ContainsFunc(s.State.Role(l.Asker).Inbox, func(v string) bool { return strings.HasPrefix(v, l.Line) }) {
		return lapseSaved(s, l.Task, a.ID)
	}

	for _, k := range s.State.Acks {
		if k.Role == l.Asker && k.Text == l.Line {
			return lapseSaved(s, l.Task, a.ID)
		}
	}

	if !queueAsker(s, l.Asker, a, l.Line) {
		return false
	}

	return lapseSaved(s, l.Task, a.ID)
}

// untilGoverned reports whether an ask's own time (todo add --until) decides what becomes of it unanswered, not the
// shelf: a decision, not a crew push, with an Until. A check and an ask with no Until are not.
func untilGoverned(a asks.Ask) bool {
	return a.Kind == asks.Decision && a.Action == nil && !a.Until.IsZero()
}

// untilPassed reports whether an open decision is past the time its asker gave and the beat has not acted on it yet: at
// Until or after, never before.
func untilPassed(a asks.Ask, now time.Time) bool {
	return a.Open() && untilGoverned(a) && a.Passed.IsZero() && !now.Before(a.Until)
}

// passUntil acts once on each open decision past its Until, a decide too; what it owes is done by settleLapses, which the
// beat runs once after it (lapseAsks). One with a recommendation takes it, as the
// owner's yes would (state yes, its waiting task answered), recorded as a decided item of the role that asked, taken by
// lapse, which the owner answers to redo it; one without stays open for him. Either way the dispatcher and the role
// that asked (when it is another, and up; one that is down the dispatcher's note names) are told once, through what a
// lapse owes (Lapse, settleLapses), and Passed in the ask's file keeps a later beat from acting again. The caller holds
// the state lock.
func passUntil(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	now := s.Now()

	for _, a := range all {
		if !untilPassed(a, now) {
			continue
		}

		when := untilClause(a.Until, now, s.Crew.Location())
		head := "Your " + a.ID + " («" + quoted(a.Text, turnHeadMax) + "») was not answered " + when
		note := a.ID + " · unanswered " + when + ", recommendation taken: " + a.Rec + "; the owner can still change it"
		line := "[zmina] " + head + ": its recommendation «" + quoted(a.Rec, turnAnswerMax) + "» is taken, as a decision " +
			"the owner can still change (on his decided list). It is recorded in the ledger (zmina log)."

		if a.Rec == "" {
			waits := "the owner"
			if to := a.Addressee(); to != "" {
				waits = "its lead " + to
			}

			note = a.ID + " · unanswered " + when + ", and it has no recommendation to take: it stays open for " + waits
			line = "[zmina] " + head + ", and it has no recommendation to take: it stays open for " + waits + "."
		}

		note += " — " + clip(a.Text, 120) + leadsAsk(a)

		asker := askerOf(s, a, "zmina")
		if asker != "" && !askerUp(s, asker) {
			note += "; " + asker + ", who asked, is down: send it this"
			asker = ""
		} else if asker != "" {
			note += "; " + asker + ", who asked, is told"
		}

		l := asks.Lapse{Note: note, At: now, TaskDone: true, Asker: asker, Line: line}

		if a.Rec == "" {
			a.Passed, a.Lapse = now, &l
			if err := store.Put(a); err != nil {
				s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

				continue
			}

			s.Log("zmina", "until-passed", a.Task, note)

			continue
		}

		if err := recordPassed(s, store, all, a, when); err != nil {
			s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

			continue
		}

		l.Task, l.Yes, l.TaskDone = a.Task, true, false
		if _, err := store.ClosePassed(a.ID, "unanswered "+when+": the recommendation is taken", l, now); err != nil {
			s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

			continue
		}

		s.Log("zmina", "lapsed", a.Task, note)
	}
}

// recordPassed records the recommendation a passed ask takes as a decided item of the role that asked, taken by lapse:
// the owner reads it on his list and answers it to redo it. One made already for this ask (a close that did not write
// after it), known by the ask's id in its text whatever day it is now, is not made again.
func recordPassed(s *shift.Shift, store *asks.Store, all []asks.Ask, a asks.Ask, when string) error {
	head := "Took " + a.ID + "'s recommendation «"
	if slices.ContainsFunc(all, func(d asks.Ask) bool {
		return d.Kind == asks.Decided && d.By == "zmina" && strings.HasPrefix(d.Text, head)
	}) {
		return nil
	}

	text := head + a.Rec + "», unanswered " + when + ": " + a.Text

	role := a.Role
	if role == "" {
		role = a.By
	}

	d, err := store.Add(asks.Ask{Kind: asks.Decided, Text: text, Title: a.Title, Project: a.Project, Task: a.Task, Role: role,
		By: "zmina", Reason: "the owner did not answer by its time (todo add --until): taken by lapse, not by the owner"}, s.Now())
	if err != nil {
		return err
	}

	s.Log(d.Role, "decided", d.Task, d.ID+": "+d.Text)

	return nil
}

// settleLapsedTask settles the waiting task a lapsed ask was about; it reports whether nothing of it is left to do.
func settleLapsedTask(s *shift.Shift, tasks *task.Store, l asks.Lapse) bool {
	if l.Task == "" {
		return true
	}

	t, err := tasks.Get(l.Task)
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(tasks.Dir, task.Normalize(l.Task)+".json")); errors.Is(statErr, os.ErrNotExist) {
			return true // the task is gone: nothing to settle
		}

		s.Log("zmina", "lapse-failed", l.Task, err.Error())

		return false
	}

	if t.State != task.Waiting || t.Answered.After(t.Updated) || t.Ignored.After(t.Updated) {
		return true
	}

	if l.Yes {
		t.Answered = s.Now()
	} else {
		t.Ignored = s.Now()
	}

	t.AnsweredBy = "zmina (lapsed)"
	if err := tasks.Put(t); err != nil {
		s.Log("zmina", "lapse-failed", l.Task, err.Error())

		return false
	}

	return true
}

// decidedExpired reports whether a decided item is past decidedKeep and still open: the list no longer shows it.
func decidedExpired(it asks.Ask, now time.Time) bool {
	return it.Kind == asks.Decided && it.Open() && now.Sub(it.Created) > decidedKeep
}

// expireDecided closes the decided items still open past decidedKeep, which the list stopped showing: they would stay
// open for good. zmina closes them itself (state ignored, no closer) and the log says which. The caller holds the state
// lock; an item that cannot be closed stays as it is, for the next time.
func expireDecided(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()

	var expired []string

	for _, a := range all {
		if !decidedExpired(a, s.Now()) {
			continue
		}

		if _, err := store.CloseBy(a.ID, asks.Ignored, "", "", s.Now()); err == nil {
			expired = append(expired, a.ID)
		}
	}

	if len(expired) > 0 {
		s.Log("", "decided-expired", "", strings.Join(expired, " "))
	}
}

func (a *app) todoEditCommand() *cobra.Command {
	var e struct {
		text, title, rec, reason, blocks, project string
		options                                   []string
		decide                                    bool
	}

	c := &cobra.Command{
		Use:   "edit <id> [--title …] [--text …] [--rec …] [--option …] [--reason …] [--blocks …] [--project …]",
		Short: "Change an open ask's words (- clears a field)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.withState(func(s *shift.Shift) error {
				store := askStore(s.Crew)

				ask, err := store.Get(args[0])
				if err != nil {
					return err
				}

				if !ask.Open() {
					return fmt.Errorf("%s is already %s", ask.ID, ask.State)
				}

				if ask.Kind == asks.Decided {
					return fmt.Errorf("%s is a decision already taken: it is not edited (record another with zmina todo decided)", ask.ID)
				}

				if ask.Action != nil {
					return fmt.Errorf("%s is a crew push zmina built from the files: it is not edited (ask again with zmina todo add --action %s %s)",
						ask.ID, ask.Action.Kind, ask.Action.Node)
				}

				var changed []string

				for _, f := range []struct {
					name, value string
					field       *string
				}{{"text", e.text, &ask.Text}, {"title", e.title, &ask.Title}, {"rec", e.rec, &ask.Rec},
					{"reason", e.reason, &ask.Reason}, {"blocks", e.blocks, &ask.Blocks},
					{"project", e.project, &ask.Project}} {
					switch f.value {
					case "":
					case "-":
						if f.name == "text" {
							return errors.New("an ask keeps its text")
						}

						*f.field = ""
						changed = append(changed, f.name+" cleared")
					default:
						*f.field = f.value
						changed = append(changed, f.name)
					}
				}

				// --option replaces the list; --option - clears it.
				if len(e.options) > 0 {
					if len(e.options) == 1 && e.options[0] == "-" {
						ask.Options = nil
						changed = append(changed, "options cleared")
					} else {
						opts, err := cleanOptions(e.options)
						if err != nil {
							return err
						}

						ask.Options = opts
						changed = append(changed, "options")
					}
				}

				// The dispatcher corrects a role's class: --decide makes it a decide, --decide=false a look.
				// A look made so now has its shelf from now: an old unclassed ask is not taken by default the beat it
				// is classed.
				if cmd.Flags().Changed("decide") {
					was := ask.Class

					ask.Class = asks.Look
					if e.decide {
						ask.Class = asks.Decide
					} else if was != asks.Look {
						ask.Looked = s.Now()
					}

					changed = append(changed, "class "+string(ask.Class))
				}

				if len(changed) == 0 {
					return errors.New("nothing to change: give --title, --text, --rec, --option, --reason, --blocks, --project or --decide")
				}

				// A recommendation or answers to pick from make it a decision; without either it is a check.
				if ask.Rec != "" || len(ask.Options) > 0 {
					ask.Kind = asks.Decision
				} else {
					ask.Kind = asks.Check
				}

				ask.Updated = s.Now()
				if err := store.Put(ask); err != nil {
					return err
				}

				s.Log(s.By, "asked", ask.Task, ask.ID+" edited: "+strings.Join(changed, ", "))
				fmt.Fprintf(a.out, "%s · %s\n", ask.ID, strings.Join(changed, ", "))

				return nil
			})
		},
	}

	c.Flags().StringVar(&e.title, "title", "", "the ask in a few plain words")
	c.Flags().StringVar(&e.text, "text", "", "the question or the check")
	c.Flags().StringVar(&e.rec, "rec", "", "the recommended answer (a decision; - makes it a check; also --recommend)")
	c.Flags().StringArrayVar(&e.options, "option", nil, "the answers the owner can pick, replacing the list (repeat it; - alone clears it)")
	c.Flags().SetNormalizeFunc(recommendIsRec)
	c.Flags().StringVar(&e.reason, "reason", "", "why, in one line")
	c.Flags().StringVar(&e.blocks, "blocks", "", "the role it holds up")
	c.Flags().StringVar(&e.project, "project", "", "the project it is for")
	c.Flags().BoolVar(&e.decide, "decide", false, "make it a decide (reaches the owner at once, never lapses); --decide=false a look")

	return c
}

func (a *app) todoLsCommand() *cobra.Command {
	var (
		asJSON, full, all bool
		to                string
	)

	c := &cobra.Command{
		Use:   "ls",
		Short: "What waits on the owner: blocking first, then overdue, oldest first; then what roles decided, newest first; the parked list's count last",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.todoList(asJSON, full, all, to)
		},
	}

	todoListFlags(c, &asJSON, &full, &all, &to)

	return c
}

// todoListFlags are todo ls's flags, which the bare todo takes too.
func todoListFlags(c *cobra.Command, asJSON, full, all *bool, to *string) {
	c.Flags().BoolVar(asJSON, "json", false, "JSON output")
	c.Flags().BoolVar(full, "full", false, "each item's whole text (default: its title, one line)")
	c.Flags().BoolVar(all, "all", false, "also the decided items a shadow rule keeps off the list (it agreed, or its verdict is not in yet)")
	c.Flags().StringVar(to, "to", "", "a lead's list instead of the owner's: the questions its workers asked it")
}

// todoList prints what waits on the owner: todo ls, and todo with no command. With to, a role's list: the asks addressed to it.
// all: the decided items a shadow rule keeps off it too.
func (a *app) todoList(asJSON, full, all bool, to string) error {
	return a.readState(func(s *shift.Shift) error {
		if to != "" {
			r, err := s.Role(to)
			if err != nil {
				return err
			}

			to = r.Name
		}

		items, problems := todoFor(s.Crew, s.Now(), s.Views(), to, all)
		withPushed(items, s.State)
		for _, p := range problems {
			fmt.Fprintln(a.err, "zmina: warning:", p)
		}

		var parked []later.Item
		if to == "" {
			parked = laterStore(s.Crew).Parked()
		}

		if asJSON {
			if items == nil {
				items = []todoItem{}
			}

			if parked == nil {
				parked = []later.Item{}
			}

			// Complete says the list is all there is: every ask, task and parked item read. A reader that
			// compares lists (a digest saying what closed) takes nothing from one that is not.
			return a.printJSON(struct {
				Items    []todoItem   `json:"items"`
				Later    []later.Item `json:"later"`
				Complete bool         `json:"complete"`
				Problems []string     `json:"problems,omitempty"`
			}{items, parked, len(problems) == 0, problems})
		}

		// A decided item waits on nobody: it is no reason to say something does.
		if !slices.ContainsFunc(items, func(it todoItem) bool { return !it.decided() }) {
			if to != "" {
				fmt.Fprintln(a.out, "nothing waits on "+to)
			} else {
				fmt.Fprintln(a.out, "nothing waits on you")
			}
		}

		// A lead that reads the owner's list is told its own waits apart.
		if lead, n := leadWaiting(s); to == "" && n > 0 {
			fmt.Fprintf(a.out, "%s: %d of your workers' questions wait on you: zmina todo ls --to %s\n", lead, n, lead)
		}

		w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)

		for _, it := range items {
			meta := it.Role
			if it.Task != "" && it.Task != it.ID {
				meta += " · " + it.Task
			}

			if it.Blocks != "" {
				meta += " · blocks " + it.Blocks
			}

			if it.Entered != "" {
				meta += " · entered by " + it.Entered
			}

			if !it.Until.IsZero() {
				meta += " · " + untilClause(it.Until, s.Now(), s.Crew.Location())
			}

			if !it.Pushed.IsZero() {
				meta += " · pushed " + it.Pushed.In(s.Crew.Location()).Format("Mon 15:04")
			}

			line := it.Text
			if !full && it.Title != "" {
				line = it.Title
			}
			switch {
			case it.Rec != "":
				line += " · recommended: " + it.Rec
				if it.Reason != "" {
					line += " (" + it.Reason + ")"
				}
			case it.Note != "":
				line += " · " + it.Note
			}

			if it.action != nil {
				line += fmt.Sprintf(" · crew push %s to %s: %s there replaced by %s; its yes through a plugin allowed it, or zmina crew push %s",
					it.action.Crew, it.action.Node, short12(it.action.Target), short12(it.action.Source), it.action.Node)
			}

			if full && len(it.Options) > 0 {
				line += " · options: " + optionsLine(it.Options)
			}

			if full && it.decided() {
				line += " · reason: " + it.Reason
				if it.Instead != "" {
					line += " · instead: " + it.Instead
				}
			}

			if !full {
				line = clip(oneLine(line), 160)
			}

			kind := it.Kind
			if it.Decide {
				kind += "!"
			}

			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", it.ID, kind, age(s.Now().Sub(it.Created)), meta, line)

			if full && it.action != nil {
				fmt.Fprint(w, it.action.Diff)
			}
		}

		if err := w.Flush(); err != nil {
			return err
		}

		if len(parked) > 0 {
			fmt.Fprintf(a.out, "later: %d parked (zmina later ls)\n", len(parked))
		}

		return nil
	})
}

// optionsLine is an ask's options for a line: 1) yes  2) no.
func optionsLine(opts []string) string {
	parts := make([]string, len(opts))
	for i, o := range opts {
		parts[i] = fmt.Sprintf("%d) %s", i+1, o)
	}

	return strings.Join(parts, "  ")
}

func (a *app) todoAnswerCommand(action string) *cobra.Command {
	short := map[string]string{
		"yes":    "Take a decision's recommendation",
		"done":   "Say a check (or a decision) is dealt with",
		"answer": "Answer an ask or a waiting task in your own words",
		"park":   "Put it on the parked list for later",
		"ignore": "Set it aside for good (no parked entry; a waiting task only leaves the todo)",
	}[action]

	// The owner's own yes, done, ignore or park on a decided item tells the dispatcher nothing.
	quiet := ""
	if action != "answer" {
		quiet = " (not when the owner closes a decided item)"
	}

	use, args := action+" <id>", cobra.ExactArgs(1)
	if action == "answer" {
		use, args = "answer <id> <text...>", cobra.MinimumNArgs(2)
	}

	var from, voice, recSum, actionSum string

	c := &cobra.Command{
		Use:   use,
		Short: short + "; the dispatcher hears it as a note" + quiet,
		Args:  args,
		RunE: func(cmd *cobra.Command, args []string) error {
			if actionSum != "" {
				return a.actionYes(cmd.Context(), args[0], voice, actionSum)
			}

			// A worker's question kept on another node is answered there, by the lead it is addressed to (lead_across.go).
			ref, far, err := a.farID(args[0], "A-")

			switch {
			case err != nil:
				return err
			case far && !ref.here && (voice != "" || recSum != "" || from != ""):
				return fmt.Errorf("%s is kept on %s: its lead answers it from here as itself, with no --from, --by or --rec-sum",
					args[0], ref.node)
			case far && !ref.here:
				return a.replyAcross(ref, action, strings.Join(args[1:], " "))
			case far:
				args[0] = ref.id
			}

			return a.withState(func(s *shift.Shift) error {
				if err := a.answerFrom(s, &from, action); err != nil {
					return err
				}

				// A plugin's answer is the owner's own, given through it: it is recorded as his, and as through the plugin.
				via, err := a.pluginVoice(s, voice)
				if err != nil {
					return err
				}

				who := from
				if via != "" {
					who = "hand"
				}

				out, err := answerTodo(s, who, via, action, args[0], strings.Join(args[1:], " "), recSum)
				if err != nil {
					return err
				}

				fmt.Fprintln(a.out, out)

				return nil
			})
		},
	}

	c.Flags().StringVar(&from, "from", "", "who answers (default $ZMINA_ROLE, else hand)")
	c.Flags().StringVar(&voice, "by", "", "a plugin answering in the owner's voice: its name, with ZMINA_PLUGIN=<name> set (see Plugins)")

	if action == "yes" {
		c.Flags().StringVar(&recSum, "rec-sum", "", "the sum of the recommendation the owner was shown (a plugin's yes carries it): refused when it is no longer the ask's")
		c.Flags().StringVar(&actionSum, "action-sum", "", "the sum of the crew push the plugin showed (its event's action_sum): the yes runs that push, once")
	}

	return c
}

// answerFrom settles who an answer is from (--from, else who runs it). The process comes first, whatever --from says: a Codex session
// actAs took for the hand over this crew alone (a shared seat of another crew of the node, or any session while a crew has a shared seat or
// does not read) acts as codex-thread here (s.By), with the reason on stderr, so what it records is the owner's words relayed, "recorded by"
// in the dispatcher's note, never his own answer: a decided item it closes is no review and the owner is not taken to be at the machine.
// With no --from it is recorded as codex-thread; a role is recorded under its own name. --from hand or ui (the owner's own) is taken only
// where ownerHand passes, else refused; any other --from names the role recording, as before.
func (a *app) answerFrom(s *shift.Shift, from *string, action string) error {
	if s.By == "hand" {
		if err := a.ownerHandIn(s, "todo "+action+" as the owner's own answer"); err != nil {
			s.By = shift.ActorCodexThread
			fmt.Fprintf(a.err, "zmina: this session acts as %s, not as the owner: %v\n", shift.ActorCodexThread, err)
		}
	}

	if *from == "" {
		*from = s.By

		return nil
	}

	if *from != "hand" && *from != "ui" {
		return nil
	}

	if err := a.ownerHandIn(s, "todo "+action+" --from "+*from); err != nil {
		return fmt.Errorf("%w (a role records what the owner said in chat without --from, under its own name)", err)
	}

	return nil
}

// pluginVoice is the plugin an answer is given through (--by): empty when none is named. The name must be a plugin of the
// crew file and ZMINA_PLUGIN must say it too, which the plugin's own run does: so an answer is never taken for a plugin's by
// a mistake. ZMINA_PLUGIN is no proof of who is speaking: any process can set it. So the run must also be one ownerHand
// passes: no role, and no Codex session a crew of the node could own (a seat's tool that sets ZMINA_PLUGIN itself is refused,
// over whichever crew it works); a plugin's own run, from the ticker or a plain terminal, carries neither. A plugin is trusted
// with the owner's voice and must itself check who is talking to it.
func (a *app) pluginVoice(s *shift.Shift, by string) (string, error) {
	by = strings.TrimSpace(by)
	if by == "" {
		return "", nil
	}

	if _, ok := s.Crew.PluginNamed(by); !ok {
		return "", fmt.Errorf("--by %s: the crew file has no plugin of that name", by)
	}

	if os.Getenv("ZMINA_PLUGIN") != by {
		return "", fmt.Errorf("--by %s: only a plugin's own run answers in its voice; ZMINA_PLUGIN=%s is not set", by, by)
	}

	// A role is never a plugin: whatever a role's environment says, it does not speak with the owner's voice.
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return "", fmt.Errorf("--by %s: a role (%s) does not answer in a plugin's voice", by, role)
	}

	if err := a.ownerHandIn(s, "an answer in plugin "+by+"'s voice"); err != nil {
		return "", fmt.Errorf("--by %s: %w", by, err)
	}

	return by, nil
}

// answeredBy is who an answer is recorded as coming from: the owner (his hand or the cockpit), a plugin he answered
// through, or the role that recorded what he said in chat; and, entered from a session of another crew, which one
// ("owner, entered by dispatcher of crew default").
func answeredBy(s *shift.Shift, from, via string) string {
	by := "role " + from

	switch {
	case via != "":
		by = "plugin " + via
	case from == "hand" || from == "ui":
		by = "owner"
	}

	if s != nil && s.Entered != "" {
		by += ", entered by " + s.Entered
	}

	return by
}

// yesShown checks that a yes takes the recommendation that was shown: a yes that names its sum (--rec-sum) is refused when
// the ask's recommendation is another now (edited since it was shown), and a plugin's yes must name one, so a button
// sent before an edit never approves what replaced it. A yes typed by hand, or given on the page, sees the ask as it is.
// Checked under the state lock, with the close that follows.
func yesShown(ask asks.Ask, action, via, recSum string) error {
	if action != "yes" || ask.Kind == asks.Decided {
		return nil
	}

	if recSum == "" {
		if via != "" {
			return fmt.Errorf("%s: this yes does not say which recommendation it was shown (a card from an older zmina): answer it again from what is shown now", ask.ID)
		}

		return nil
	}

	if asks.RecSum(ask.Rec) != strings.ToLower(strings.TrimSpace(recSum)) {
		return fmt.Errorf("%s: the recommendation changed since it was shown; it is now: %s", ask.ID, clip(ask.Rec, 200))
	}

	return nil
}

// answerTodo closes an ask (yes, done, answer, park) or answers a waiting task (answer, park), and queues the
// answer for the dispatcher as a note from `from` — "A-3 · yes: <rec>", "T-62 · <words>", "A-4 · later" — unless
// `from` is the dispatcher itself. A decided ask is the owner's to read: when he closes it with yes, done, ignore or park
// (in a terminal, on the page, through a plugin) nothing is queued (reviewed, fine), and an answer queues "A-5 · redo:
// <words> — decided: <text>" (he disagrees: the dispatcher acts on it). A role that closes one records what the owner
// said, as for any ask: the dispatcher is told. The role that asked an ask that is not a decided one is given the answer too
// (tellAsker), and the dispatcher's note says so; when that role is not up, it is not, and the note says the dispatcher sends it. via is the plugin the owner answered through, when he did: the note says so. The first
// answer wins: an item that is closed or answered already is refused, whoever answers. The caller holds the state lock. It
// returns the line to print.
func answerTodo(s *shift.Shift, from, via, action, id, words, recSum string) (string, error) {
	id = asks.Normalize(id)
	if action == "answer" && strings.TrimSpace(words) == "" {
		return "", errors.New("an answer needs words")
	}

	var (
		note string
		// reviewed is a decided ask the owner read and found fine (or parked): nothing is queued. decided is any answer to
		// a decided ask, which is no answer to the task it is about.
		reviewed, decided bool
		// told is the role that asked, given the answer as well (tellAsker); "" when none was. down is the role that asked when
		// it is not up: it is not given the answer, the dispatcher sends it (its send starts the seat).
		told, down string
	)

	switch {
	case strings.HasPrefix(id, "A-"):
		store := askStore(s.Crew)

		ask, err := store.Get(id)
		if err != nil {
			return "", err
		}

		// A question addressed to a role (a worker's, to its lead) is that role's to answer, or the owner's own.
		lead, err := addressedAnswer(ask, s.Crew.Canonical(from), via)
		if err != nil {
			return "", err
		}

		if lead {
			return leadAnswer(s, from, action, ask, words, recSum)
		}

		st := map[string]asks.State{"yes": asks.Yes, "done": asks.Done, "answer": asks.Answered,
			"park": asks.Parked, "ignore": asks.Ignored}[action]
		decided = ask.Kind == asks.Decided
		reviewed = decided && action != "answer" && (from == "hand" || from == "ui" || via != "")

		// A crew push's yes runs it: it is the owner's through a plugin allowed it, with the sum of the diff it showed (actionYes),
		// never a yes on the page, in a terminal or from a role.
		if action == "yes" && ask.Action != nil {
			return "", fmt.Errorf("%s is a crew push: its yes is the owner's, through a plugin the crew file allows it, with the sum "+
				"of the diff it showed; in a terminal, zmina crew push %s does it yourself", ask.ID, ask.Action.Node)
		}

		if action == "yes" && ask.Rec == "" && !decided {
			return "", fmt.Errorf("%s has no recommendation to say yes to: answer it", ask.ID)
		}

		if err := yesShown(ask, action, via, recSum); err != nil {
			return "", err
		}

		wasAgreed := ""
		if ask.Rule != nil {
			wasAgreed = ask.Rule.Agreed
		}

		// The first answer wins: an item closed already is refused before anything is written, its kind's demotion too.
		if err := ask.Answerable(); err != nil {
			return "", err
		}

		// His answer in words to an item a rule took demotes its kind before the item closes: a close that stops halfway leaves
		// the kind demoted, never his answer without it.
		if st == asks.Answered {
			if err := ruleDemote(s, ask, answeredBy(s, from, via), words); err != nil {
				return "", err
			}
		}

		if ask, err = store.CloseBy(ask.ID, st, words, answeredBy(s, from, via), s.Now()); err != nil {
			return "", err
		}

		// His answer is compared with a shadow rule's verdict; a decided item he found fine was compared already.
		if ask.Rule != nil && ask.Rule.Agreed != wasAgreed {
			if err := ruleSettled(s, ask, true); err != nil {
				return "", err
			}
		}

		// What the role that asked is told the owner chose: his words, or where a park put it.
		chosen := words

		switch action {
		case "yes":
			note = ask.ID + " · yes"
			if ask.Rec != "" {
				note += ": " + ask.Rec
			}
		case "done":
			note = ask.ID + " · done"
		case "answer":
			note = ask.ID + " · " + words
			if decided {
				note = ask.ID + " · redo: " + words
			}
		case "ignore":
			note = ask.ID + " · ignored"
		case "park":
			it, err := laterStore(s.Crew).Add(later.Item{Text: ask.Text, Note: "from " + ask.ID, By: from}, s.Now())
			if err != nil {
				return "", err
			}

			note = ask.ID + " · later (" + it.ID + ")"
			chosen = it.ID
		}

		// A redo of an item a rule took demotes its kind to shadow at once.
		demoted, err := ruleRedone(s, ask, words)
		if err != nil {
			return "", err
		}

		note += demoted

		if decided {
			note += " — decided: " + clip(ask.Text, 120)
		} else {
			note += " — " + clip(ask.Text, 120)
			told, down = tellAsker(s, ask, from, via, action, chosen)
		}

		id = ask.ID
	case strings.HasPrefix(id, "T-"):
		t, err := taskStore(s.Crew).Get(id)
		if err != nil {
			return "", err
		}

		// The first answer wins over a plugin's: a waiting task the owner has answered, or set aside, since it last changed
		// waits on him no more, and a late tap on a phone does not answer it again. At the keyboard a follow-up answer, or one
		// after he set it aside, is his to give as it always was.
		if via != "" && t.State == task.Waiting && (action == "answer" || action == "park" || action == "ignore") &&
			(t.Answered.After(t.Updated) || t.Ignored.After(t.Updated)) {
			return "", fmt.Errorf("%s is already answered (a plugin's answer is its first: answer it in a terminal to say more)", t.ID)
		}

		switch action {
		case "answer":
			note = t.ID + " · " + words
		case "park":
			note = t.ID + " · later"
		case "ignore":
			// Off the todo only: the task itself stays as it is.
			t.Ignored, t.AnsweredBy = s.Now(), answeredBy(s, from, via)
			if err := taskStore(s.Crew).Put(t); err != nil {
				return "", err
			}

			note = t.ID + " · ignored"
		default:
			return "", fmt.Errorf("%s is a task: answer, park or ignore it", t.ID)
		}

		id = t.ID
	case strings.HasPrefix(id, "L-"):
		store := laterStore(s.Crew)

		it, err := store.Get(id)
		if err != nil {
			return "", err
		}

		switch action {
		case "back":
			// The dispatcher brings it back: it takes the item into a task (zmina later take) or asks.
			if !it.Open() {
				return "", fmt.Errorf("%s is already %s", it.ID, it.State)
			}

			// Off the todo: the turn is the dispatcher's.
			if !it.Back.IsZero() {
				it.Back = time.Time{}
				if err := store.Put(it); err != nil {
					return "", err
				}
			}

			note = it.ID + " · bring back — " + clip(it.Text, 120)
		case "drop", "done":
			st := map[string]later.State{"drop": later.Dropped, "done": later.Done}[action]
			if it, err = store.Close(it.ID, st, "", s.Now()); err != nil {
				return "", err
			}

			note = it.ID + " · " + string(st) + " — " + clip(it.Text, 120)
		case "park":
			// Back on the parked list, off the todo; nothing for the dispatcher to do.
			if !it.Open() {
				return "", fmt.Errorf("%s is already %s", it.ID, it.State)
			}

			it.Back = time.Time{}
			if err := store.Put(it); err != nil {
				return "", err
			}

			s.Log(from, "later", it.ID, "parked again")

			return it.ID + " · parked again", nil
		default:
			return "", fmt.Errorf("%s is parked: bring it back, park it again, or drop it", it.ID)
		}

		id = it.ID
	default:
		return "", fmt.Errorf("%s: not an ask (A-n), a waiting task (T-n) or a parked item (L-n)", id)
	}

	switch {
	case via != "":
		// Through a plugin: the owner's own answer, given on his phone or wherever the plugin reaches him.
		note += " (answered through plugin " + via + ")"
	case from != "hand" && from != "ui" && s.By != "hand" && s.By != "ui":
		// A role that records what the owner said in chat says so: the answer is his words relayed, not his own click.
		note += " (the owner's answer in chat, recorded by " + from + ")"
	}

	// The role that asked has the answer already: the dispatcher need not pass it on.
	// A role that asked and is not up has nothing yet: the dispatcher sends it the answer, and its send starts the seat.
	var toldSay string

	switch {
	case told != "":
		note += "; " + told + ", who asked, is told"
		toldSay = "; told " + told
	case down != "":
		note += "; " + down + ", who asked, is down: send it the answer"
		toldSay = "; " + down + " is down: not told"
	}

	// The note is how the dispatcher hears an answer given elsewhere; one it records itself it has already.
	role, _, _ := strings.Cut(from, "#")
	self := role == s.Crew.Dispatcher

	// The answer is written already: its note is queued past a full queue, never refused (OwnerNote).
	if !self && !reviewed {
		if _, err := s.OwnerNote(from, note); err != nil {
			return "", err
		}
	}

	// The task's turn is the dispatcher's now: it leaves the todo until the task changes. A decided item is not the
	// task's question, so it leaves the task as it is.
	if !decided {
		if err := markTaskAnswered(s, id, from, via); err != nil {
			return "", err
		}
	}

	s.Log(from, "answered", taskOf(s, id), note)

	// An answer given in a terminal says the owner is at the machine, which holds a plugin's pushes for a while.
	if from == "hand" && via == "" {
		touchOwner(s)
	}

	if self {
		return id + " · " + action + " · recorded" + toldSay, nil
	}

	if reviewed {
		if action == "park" {
			return id + " · park · parked, nothing queued", nil
		}

		return id + " · " + action + " · reviewed, nothing queued", nil
	}

	// The answer goes to the dispatcher now when it can take it, else with the beat.
	s.Deliver()

	return id + " · " + action + " · queued for the dispatcher" + toldSay, nil
}

// tellAsker queues the owner's answer to an ask for the role that asked it, as a line that waits for its ack and is about the ask's
// task (send --when-idle --task), so that nobody passes it on by hand. It returns the role told, "" when none was: the asker is the
// owner, the dispatcher (its note is the answer), the one recording the answer, a role the crew file no longer has, one placed on
// another node or moving there, or its queue is full (logged). An asker that is not up (as send sees it: never started, released,
// put down) is not told and nothing is queued for it: it is returned as down, for the dispatcher to send it the answer, whose send
// starts the seat; the answer alone starts no seat. The ask is closed before this, and stays so whatever happens here. words is the
// owner's text for an answer, the parked item's id for a park.
func tellAsker(s *shift.Shift, ask asks.Ask, from, via, action, words string) (told, down string) {
	asker := askerOf(s, ask, from)
	if asker == "" {
		return "", ""
	}

	var chose string

	switch action {
	case "yes":
		chose = "yes, your recommendation «" + quoted(ask.Rec, turnAnswerMax) + "»"
	case "done":
		chose = "done"
	case "answer":
		chose = "«" + quoted(words, turnAnswerMax) + "»"
	case "park":
		chose = "parked for later as " + words
	case "ignore":
		chose = "set aside"
	default:
		return "", ""
	}

	if !askerUp(s, asker) {
		return "", asker
	}

	switch {
	case via != "":
		chose += ", through plugin " + via
	case from == "ui":
		chose += ", on the page"
	case from == "hand":
		chose += ", in a terminal"
	default:
		chose += ", said in chat and recorded by " + from
	}

	line := "[zmina] The owner answered your " + ask.ID + " («" + quoted(ask.Text, turnHeadMax) + "»): " + chose +
		". It is recorded in the ledger (zmina log)."

	if !queueAsker(s, asker, ask, line) {
		return "", ""
	}

	return asker, ""
}

// askerOf is the role that asked an ask, to be told what became of it, "" when none is: the asker is the owner, the
// dispatcher (its note says it), from (the one recording the answer), a role the crew file no longer has, one placed on
// another node or moving there.
func askerOf(s *shift.Shift, ask asks.Ask, from string) string {
	asker := ask.Role
	if asker == "" {
		asker = ask.By
	}

	// An asker known by an old name (was:) is the role it stands for now: the one running, to be told.
	asker = s.Crew.Canonical(asker)

	base, _, _ := strings.Cut(asker, "#")
	if asker == "" || asker == "hand" || asker == "ui" || base == s.Crew.Dispatcher || asker == from {
		return ""
	}

	if _, err := s.Role(asker); err != nil || s.PlacedAway(asker) != "" || s.MovingLine(asker) != "" {
		return ""
	}

	return asker
}

// askerUp reports whether the role that asked is up, as send sees it: a line for one that is not would wait for a start
// nobody makes, so the dispatcher sends it instead.
func askerUp(s *shift.Shift, asker string) bool {
	pane, err := s.Tmux.Probe(asker)

	return err == nil && pane.State == tmux.Up
}

// queueAsker queues line for the role that asked ask, about the ask's task, waiting for its ack; it reports whether it is
// queued (a full queue is logged).
func queueAsker(s *shift.Shift, asker string, ask asks.Ask, line string) bool {
	if _, err := s.QueueTrackedFrom(asker, line, shift.Facts{From: "zmina", Task: ask.Task}); err != nil {
		s.Log(asker, "not-told", ask.Task, ask.ID+": not queued for the role that asked: "+err.Error())

		return false
	}

	return true
}

// markTaskAnswered marks the waiting task an answered ask or task is about as answered: its turn is the dispatcher's now, and it
// leaves the todo until it changes. A failure is partial: the ask is closed and the dispatcher's note queued, which are kept.
func markTaskAnswered(s *shift.Shift, id, from, via string) error {
	tid := taskOf(s, id)
	if tid == "" {
		return nil
	}

	store := taskStore(s.Crew)
	if t, err := store.Get(tid); err == nil && t.State == task.Waiting {
		t.Answered, t.AnsweredBy = s.Now(), answeredBy(s, from, via)
		if err := store.Put(t); err != nil {
			return shift.Partial(err)
		}
	}

	return nil
}

// taskOf is the task an ask or a task id is about, for the log.
func taskOf(s *shift.Shift, id string) string {
	if strings.HasPrefix(id, "T-") {
		return id
	}

	if ask, err := askStore(s.Crew).Get(id); err == nil {
		return ask.Task
	}

	return ""
}
