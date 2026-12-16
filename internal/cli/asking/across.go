package asking

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/txt"
)

// replyAcross sends an answer to, or a lift of, ask ref.id kept on ref.node, from the calling role: the node there checks the
// ask is addressed to it. A park is the owner's list's: a lead lifts what it cannot settle.
func (a *area) replyAcross(ref peercli.FarRef, action, words string) error {
	switch {
	case action == "park":
		return fmt.Errorf("%s/%s waits on you, not on the owner: answer it, or lift it to him (zmina todo lift %s/%s)",
			ref.Node, ref.ID, ref.Node, ref.ID)
	case action == "answer" && strings.TrimSpace(words) == "":
		return errors.New("an answer needs words")
	}

	head := action + " " + ref.ID
	if words != "" {
		head += ": " + words
	}

	return a.FarSend(a.App, ref, "an answer to it", mesh.KindAskReply, mesh.AskReply{AskID: ref.ID, Action: action, Answer: words}, head)
}

// farLead is the lead role works under when that lead runs on another node of the crew, with the way a line to it goes from here:
// "" and nil when role has no lead, its lead runs here or is moving, the caller is not role itself, or no line to it can go from
// here (the question then goes to the owner, as it did before).
func (a *area) farLead(s *shift.Shift, role string) (string, *crewline.AcrossFrom) {
	r, err := s.Role(role)
	if err != nil || r.Lead == "" || todoflow.BaseRole(s.By) != todoflow.BaseRole(role) {
		return "", nil
	}

	lr, err := s.Role(r.Lead)
	if err != nil || s.Crew.PlacedHere(lr) || s.MovingLine(r.Lead) != "" {
		return "", nil
	}

	x, err := crewline.AcrossOf(a.CrewKey(), s, r.Lead, "", "a question to it")
	if err != nil || x == nil {
		return "", nil
	}

	return r.Lead, x
}

// tellFarLead sends a worker's lead on another node a line of the question ask (on its list, or on the owner's for security), as
// tellLead says it to a lead here, with the ask named <node>/A-n. A line that cannot be queued leaves the question on the owner's
// list. It returns what the asker is told on stderr.
func (a *area) tellFarLead(s *shift.Shift, x *crewline.AcrossFrom, lead string, ask asks.Ask) string {
	ref := txt.IfEmpty(s.Crew.Here, s.Node) + "/" + ask.ID

	var text string

	if ask.ForOwner() {
		text = "your worker asked the owner " + ref + " «" + todoflow.Quoted(todoflow.CmpTitle(ask), todoflow.TurnHeadMax) + "»: a question about " +
			"security goes to him at once; his answer goes to " + ask.Role + "."
	} else {
		text = "asks you " + ref + " " + farQuestion(ask) + ": answer it with zmina todo yes|done|answer " + ref +
			", or lift it to the owner with zmina todo lift " + ref + " (it is kept there; this line is all of it that reaches you)."
	}

	about := ""
	if ask.Task != "" {
		about = x.Me.Name + " " + ask.Task
	}

	where := ask.ID + " is on the list of your lead " + lead + " on " + x.Node + ", who"
	if ask.ForOwner() {
		where = ask.ID + " is on the owner's list (security), and your lead " + lead + " on " + x.Node
	}

	line, err := crewline.QueueAcross(s, x, lead, mesh.KindCrewLine, mesh.CrewLine{Text: text, Task: about}, text, about)
	if err != nil {
		if ask.ForOwner() {
			return where + " could not be told: " + err.Error()
		}

		// Its lead never hears of it: the owner's list has it, as it would have before leads.
		ask.To, ask.Updated = "", s.Now()
		if perr := cli.AskStore(s.Crew).Put(ask); perr != nil {
			return ask.ID + ": its lead " + lead + " on " + x.Node + " could not be told (" + err.Error() + "), and it stays on its list: " +
				perr.Error()
		}

		return ask.ID + " is on the owner's list: its lead " + lead + " on " + x.Node + " could not be told: " + err.Error()
	}

	s.Log(x.From, "line-across", ask.Task, fmt.Sprintf("%s to %s on %s: %s", line.Rec.RequestID, lead, x.Node, ask.ID))

	return where + " is sent it (zmina lines receipts show " + line.Rec.RequestID + "; it goes with the next sync)"
}

// farQuestionMax bounds farQuestion, as its line's body encodes it: the rest of the line and its envelope fit with it into what a
// node that has not said it takes more takes (mesh.OldBodyMax), so a long question is cut rather than its line refused.
const farQuestionMax = 2400

// farQuestionLeast is the fewest characters farQuestion cuts each part to: twelve options of it still fit.
const farQuestionLeast = 16

// farQuestion is a worker's question as its lead on another node reads it, whole: the line is all of it that crosses (no read of an
// ask kept on another node is built), so it carries the question, not only its title, with the options and the recommendation and
// its reason, each bounded as a line quotes them, and cut shorter while the whole is over farQuestionMax.
func farQuestion(ask asks.Ask) string {
	n := todoflow.TurnAnswerMax
	for {
		q := farQuestionCut(ask, n)
		if b, err := json.Marshal(q); err != nil || len(b) <= farQuestionMax || n <= farQuestionLeast {
			return q
		}

		n = n * 3 / 4
	}
}

// farQuestionCut is farQuestion with the question, the recommendation and its reason each cut to n characters.
func farQuestionCut(ask asks.Ask, n int) string {
	head := min(n, todoflow.TurnHeadMax)

	q := "«" + todoflow.Quoted(ask.Text, n) + "»"
	if t := strings.TrimSpace(ask.Title); t != "" && t != strings.TrimSpace(ask.Text) {
		q = "«" + todoflow.Quoted(t, head) + "»: " + q
	}

	if len(ask.Options) > 0 {
		opts := make([]string, 0, len(ask.Options))
		for _, o := range ask.Options {
			opts = append(opts, "«"+todoflow.Quoted(o, head)+"»")
		}

		q += " · options: " + strings.Join(opts, " | ")
	}

	if ask.Rec != "" {
		q += " · recommended: «" + todoflow.Quoted(ask.Rec, n) + "»"
		if ask.Reason != "" {
			q += ", because «" + todoflow.Quoted(ask.Reason, n) + "»"
		}
	}

	return q
}

// withPushed sets each todo item's last push from the state.
func withPushed(items []todolist.Item, st *shift.State) {
	for i := range items {
		items[i].Pushed = st.Pushed[items[i].ID]
	}
}
