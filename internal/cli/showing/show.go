package showing

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// Every id zmina prints is one of six families. zmina show reads any of them as a few plain lines — what it is in
// words, who has it, where it stands and since when, the one command to act — so output that names only an id
// is never a dead end.

// anyIDRe is an id of any family, any case: T-14, A-3, L-7, S-12, R-4, LS-2.
var anyIDRe = regexp.MustCompile(`^(?i)(T|A|L|S|R|LS)-?([0-9]{1,7})$`)

// workIDRe is a work's id: works are shown by their own command.
var workIDRe = regexp.MustCompile(`^(?i)W-?0*([1-9][0-9]{0,6})$`)

// idFamilies names the families in words, for a miss.
const idFamilies = "T-n (task), A-n (question or check for the owner), L-n (parked), S-n (a line waiting for an ack), " +
	"R-n (reminder or alarm), LS-n (lesson)"

func init() { commands.Add(cli.GroupOwner, build((*area).showCommand)) }

func (a *area) showCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>...",
		Short: "Any id in words: a task, question, parked item, line, reminder or lesson (T-, A-, L-, S-, R-, LS-)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ids := make([]string, 0, len(args))

			for _, arg := range args {
				if m := crewline.FarIDRe.FindStringSubmatch(strings.TrimSpace(arg)); m != nil {
					return fmt.Errorf("%s is kept on %s, and show reads this node's only: a question of a worker there came "+
						"to its lead whole in its line, and a task there comes back as its outcomes (result, closure)", arg, m[1])
				}

				id, err := normalID(arg)
				if err != nil {
					return err
				}

				ids = append(ids, id)
			}

			return a.ReadState(func(s *shift.Shift) error {
				var x *board.ItemIndex

				for i, id := range ids {
					if i > 0 {
						fmt.Fprintln(a.Out)
					}

					fam, _, _ := strings.Cut(id, "-")
					switch fam {
					case "T", "L", "A":
						if x == nil {
							x = board.ReadItemIndex(s)
						}

						fmt.Fprint(a.Out, itemText(x.Card(id), x.Now))
					case "S":
						fmt.Fprint(a.Out, a.lineText(s, id))
					case "R":
						fmt.Fprint(a.Out, alarmText(s, id))
					case "LS":
						fmt.Fprint(a.Out, lessonText(s, id))
					}
				}

				return nil
			})
		},
	}
}

// normalID reads an id of any family in any case, with or without its dash: t-14, T14, ls-2.
func normalID(s string) (string, error) {
	m := anyIDRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		if w := workIDRe.FindStringSubmatch(strings.TrimSpace(s)); w != nil {
			return "", fmt.Errorf("a work has its own command: zmina work show W-%s", w[1])
		}

		return "", fmt.Errorf("%q is no id zmina knows: %s", s, idFamilies)
	}

	return strings.ToUpper(m[1]) + "-" + strings.TrimLeft(m[2], "0"), nil
}

// cardText is a board.TextCard's lines.
func cardText(head string, lines []string, act string) string {
	return board.TextCard{Head: head, Lines: lines, Act: act}.String()
}

// itemText is a task, parked item or ask as the cockpit's card says it, in lines.
func itemText(c board.ItemCard, now time.Time) string {
	if !c.Found {
		return cardText(c.ID+" · not found in this crew's ledger", nil, "")
	}

	if c.Ask != nil {
		q := c.Ask
		who := "from " + txt.Dash(q.Role)
		if q.Task != "" {
			who += " · about " + q.Task
		}

		state := map[string]string{"need": "waits on the owner", "parked": "parked", "done": "answered"}[c.State]
		act := ""
		if c.State == "need" {
			act = "zmina todo answer " + q.ID + " \"<answer>\""
			switch {
			case c.Decision != nil && c.Decision.Action == "done":
				act = "zmina todo done " + q.ID
			case c.Decision != nil && c.Decision.Action == "yes":
				act = "zmina todo yes " + q.ID + " (its recommendation), or " + act
			}
		}

		title := txt.Clip(firstOf(q.Title, cli.OneLine(q.Text)), 160)
		asks := txt.Clip(cli.OneLine(q.Text), 300)
		if asks == title {
			asks = ""
		}

		// A decided item waits on nobody: the role took it, and the owner reads it.
		if q.Decided() {
			state = map[string]string{"need": "to review", "parked": "parked", "done": "reviewed"}[c.State]
			switch {
			case q.State == "ignored" && q.ClosedBy == "":
				state = "closed after a week, not reviewed"
			case q.State == "answered":
				state = "answered, to be redone"
			}

			if c.State == "need" {
				act = "zmina todo done " + q.ID + " (fine) / zmina todo answer " + q.ID + " \"<what to redo>\""
			}

			about := ""
			if q.Task != "" {
				about = " · about " + q.Task
			}

			return cardText(q.ID+" · "+title, []string{
				"decided by " + txt.Dash(q.Role) + " · " + state + " · " + txt.Age(now.Sub(c.Since)) + about,
				txt.IfSet("decided: ", asks),
				txt.IfSet("reason: ", q.Reason),
				txt.IfSet("instead: ", q.Instead),
				txt.IfSet("checked: ", q.Checked.Line(time.Local)),
				txt.IfSet("to: ", q.To),
				txt.IfSet("entered by: ", q.Entered),
				txt.IfSet("closed by: ", closedBy(q)),
			}, act)
		}

		forWhom := "the owner"
		if r := q.To; r != "" {
			forWhom = r
		}

		return cardText(q.ID+" · "+title, []string{
			string(q.Kind) + " for " + forWhom + " · " + state + " · " + txt.Age(now.Sub(c.Since)) + " · " + who,
			txt.IfSet("asks: ", asks),
			txt.IfSet("recommends: ", q.Rec),
			txt.IfSet("checked: ", q.Checked.Line(time.Local)),
			txt.IfSet("entered by: ", q.Entered),
			txt.IfSet("closed by: ", closedBy(q)),
			txt.IfSet("rule: ", q.Rule),
		}, act)
	}

	var at board.ItemStep
	chain := make([]string, 0, len(c.Chain))

	for i, st := range c.Chain {
		word := st.ID
		if i == c.At {
			at = st
			word += " (this)"
		}

		chain = append(chain, word)
	}

	head := c.Chain[len(c.Chain)-1]
	kind := map[string]string{"task": "task", "later": "parked item"}[at.Kind]

	where := ""
	if at.Project != "" {
		where = " · project " + at.Project
	}

	lines := []string{
		kind + " · " + itemState(c) + " · " + txt.Age(now.Sub(c.Since)) + where,
	}

	if len(chain) > 1 {
		lines = append(lines, "one piece of work: "+strings.Join(chain, " → "))
	}

	lines = append(lines, txt.IfSet("note: ", txt.Clip(cli.OneLine(at.Note), 300)), txt.IfSet("result: ", txt.Clip(cli.OneLine(at.Result), 300)))

	act := "zmina task show " + head.ID
	if head.Kind == "later" {
		act = "zmina later take " + head.ID + " <role>"
		if c.State != "parked" {
			act = "zmina log --task " + head.ID
		}
	}

	return cardText(at.ID+" · "+txt.Clip(firstOf(cli.OneLine(at.Title), "(no title)"), 160), lines, act)
}

// itemState is where a piece of work stands, in words.
func itemState(c board.ItemCard) string {
	switch c.State {
	case "need":
		return "waits on the owner"
	case "busy":
		return c.Who + " is on it"
	case "with":
		if c.Idle {
			return "with " + c.Who + " (idle)"
		}

		return "with " + c.Who
	case "queued":
		return "handed to " + c.Who + ", not taken yet"
	case "on":
		return "waits on " + c.Who
	case "parked":
		if c.Back != "" {
			return "waits to be taken back"
		}

		if c.Who != "" {
			return "parked (from " + c.Who + ")"
		}

		return "parked"
	}

	return c.State
}

// lineText is a line that waits, or waited, for its reader's ack.
func (a *area) lineText(s *shift.Shift, id string) string {
	c, _ := itemview.LineCard(s, id)

	return c.String()
}

// alarmText is a reminder or alarm.
func alarmText(s *shift.Shift, id string) string {
	c, _ := itemview.AlarmCard(s, id)

	return c.String()
}

// lessonText is a lesson.
func lessonText(s *shift.Shift, id string) string {
	c, _ := itemview.LessonCard(s, id)

	return c.String()
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}

	return ""
}

// closedBy is who closed an ask, for its card: only once it is closed, and only when that close was entered from a session of
// another crew (who closed any other is the ledger's to tell, as it always was).
func closedBy(q *board.ItemAsk) string {
	if q.Open || !strings.Contains(q.ClosedBy, ", entered by ") {
		return ""
	}

	return q.ClosedBy
}
