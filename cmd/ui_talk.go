package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The talker: the owner asks about the works, or has one filed or changed, in a window docked on the board. Each message
// is a fresh run of a model given the works as the snapshot has them, the work the owner has open, and the last few lines
// of the talk: it keeps nothing between messages, so its context never grows. It answers, and names what to do from a
// short list (file a work, change one, make one a part of another, drop one, answer what a work asks the owner); zmina
// does each with its own commands, as the talker. It never drives a role: no line to a role, no task of its own making
// but a new work's first step.

const (
	talkModel   = "sonnet"
	talkBudget  = 0.40
	talkTimeout = 3 * time.Minute
	// talkHistory is how many earlier lines of the talk a message carries, talkLine how much of each.
	talkHistory = 8
	talkLine    = 1200
	// talkActions is the most actions one message may take.
	talkActions = 8
	talkSchema  = `{"type":"object","properties":{"reply":{"type":"string"},"actions":{"type":"array","items":{"type":"object",` +
		`"properties":{"op":{"type":"string","enum":["new","set","part","drop","answer"]},"crew":{"type":"string"},` +
		`"id":{"type":"string"},"title":{"type":"string"},"why":{"type":"string"},"done_when":{"type":"string"},` +
		`"parent":{"type":"string"},"now":{"type":"string"},"note":{"type":"string"},"plan_role":{"type":"string"},` +
		`"step_role":{"type":"string"},"asked":{"type":"string"},"ask":{"type":"string"},"answer":{"type":"string"}},` +
		`"required":["op","crew"]}}},"required":["reply","actions"]}`
)

// talkSeat runs the model; tests replace it.
var talkSeat = func(namespace string) lesson.Seat {
	return lesson.ClaudeSeatWithin(namespace, talkModel, talkTimeout)
}

// talkRun runs a zmina command for the talker; tests replace it.
var talkRun = func(ctx context.Context, crewPath string, args ...string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}

	cmd := exec.CommandContext(ctx, self, append([]string{"--crew", crewPath}, args...)...)
	cmd.Env = append(os.Environ(), "ZMINA_ROLE=talker")

	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", errors.New(strings.TrimSpace(string(out)))
	}

	return strings.TrimSpace(string(out)), nil
}

// talkLineIn is one line of the talk as the page keeps it.
type talkLineIn struct {
	Who  string `json:"who"`
	Text string `json:"text"`
}

// talkIn is a message to the talker.
type talkIn struct {
	Text string `json:"text"`
	// Crew and ID are the work the owner has open, if one is.
	Crew    string       `json:"crew"`
	ID      string       `json:"id"`
	History []talkLineIn `json:"history"`
	Lang    string       `json:"lang"`
}

// talkAction is one thing the talker has zmina do.
type talkAction struct {
	Op       string `json:"op"`
	Crew     string `json:"crew"`
	ID       string `json:"id,omitempty"`
	Title    string `json:"title,omitempty"`
	Why      string `json:"why,omitempty"`
	DoneWhen string `json:"done_when,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Now      string `json:"now,omitempty"`
	Note     string `json:"note,omitempty"`
	PlanRole string `json:"plan_role,omitempty"`
	StepRole string `json:"step_role,omitempty"`
	Asked    string `json:"asked,omitempty"`
	Ask      string `json:"ask,omitempty"`
	Answer   string `json:"answer,omitempty"`
}

// talkOut is the talker's answer and what zmina did of it.
type talkOut struct {
	Reply  string   `json:"reply"`
	Done   []string `json:"done"`
	Failed []string `json:"failed"`
}

// talkArgs are the zmina arguments of an action, or why it is not one the talker may take.
func talkArgs(x talkAction) ([]string, error) {
	need := func(v, name string) error {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s: no %s", x.Op, name)
		}

		return nil
	}

	switch x.Op {
	case "new":
		args := []string{"work", "new", "--title", x.Title, "--why", x.Why, "--done-when", x.DoneWhen}
		if x.Parent != "" {
			args = append(args, "--parent", x.Parent)
		}

		switch {
		case x.PlanRole != "":
			args = append(args, "--plan", x.PlanRole)
		case x.StepRole != "":
			args = append(args, "--step", x.StepRole, "--asked", x.Asked)
		}

		return args, nil
	case "set":
		if err := need(x.ID, "id"); err != nil {
			return nil, err
		}

		args := []string{"work", "set", x.ID}
		for _, f := range [][2]string{{"--title", x.Title}, {"--why", x.Why}, {"--done-when", x.DoneWhen}, {"--now", x.Now}} {
			if f[1] != "" {
				args = append(args, f[0], f[1])
			}
		}

		return args, nil
	case "part":
		if err := errors.Join(need(x.ID, "id"), need(x.Parent, "parent")); err != nil {
			return nil, err
		}

		return []string{"work", "part", x.ID, x.Parent}, nil
	case "drop":
		if err := need(x.ID, "id"); err != nil {
			return nil, err
		}

		return []string{"work", "drop", x.ID, "--note", txt.Or(x.Note, "the owner said so in the talk")}, nil
	case "answer":
		if err := errors.Join(need(x.Ask, "ask"), need(x.Answer, "answer")); err != nil {
			return nil, err
		}

		return []string{"todo", "answer", x.Ask, x.Answer, "--from", "talker"}, nil
	}

	return nil, fmt.Errorf("%q is not something the talker does", x.Op)
}

// talkPrompt is what the model is given: how to talk, the works, the open one, the talk so far and the message.
func talkPrompt(in talkIn, s board.Snapshot, open *board.WorkPage, lang string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "You are the talker of an AI team: the owner asks you about the team's work, or has it changed. Answer in "+
		"the language with the code %q, plain short sentences, no ids, commands or jargon in the words he reads. Say what you "+
		"do not know.\n\n"+
		"The team's work is kept as works: an outcome the owner receives (a released version, a sent letter, a document), "+
		"done in steps by the team's roles; a work can be made of other works (its parts).\n\n"+
		"You may have zmina do these, only when the owner's message asks for it (his word, not your idea), each as an action:\n"+
		"- new: file a work: title is what changes for the owner, never the doing (\"A new release is out\", not \"Review the "+
		"release\"); why; done_when, a check anyone can run; parent to make it a part of another; plan_role when it is broad "+
		"(its first step makes the plan), or step_role with asked for its first step. Pick roles only from the crew's list.\n"+
		"- set: change a work's title, why, done_when or its now line.\n- part: make work id a part of parent.\n"+
		"- drop: drop a work the owner no longer wants, with a note.\n"+
		"- answer: answer an ask (A-n) the owner answered in his message, with his words.\n"+
		"crew is the work's crew as listed. You never message a role, start one, or file a task outside a new work. A yes "+
		"for something to go outside (send, publish, pay) is his own click on the ask, never yours: tell him so.\n"+
		"Ask him when it is not clear what he wants; take no action then.\n\n", lang)

	b.WriteString("Crews and their roles:\n")

	for _, c := range s.Crews {
		if c.Retired {
			continue
		}

		var roles []string
		for _, r := range c.Roles {
			roles = append(roles, r.Role)
		}

		fmt.Fprintf(&b, "- %s: %s\n", c.Key, strings.Join(roles, ", "))
	}

	b.WriteString("\nOpen works (crew/id · state · title · now):\n")

	n := 0

	for _, w := range s.Works {
		if !w.Status.State.Open() {
			continue
		}

		n++
		parent := ""
		if len(w.Parents) > 0 {
			parent = " · part of " + strings.Join(w.Parents, ", ")
		}

		fmt.Fprintf(&b, "- %s/%s · %s · %s · %s%s\n", w.Crew, w.ID, w.Status.State, w.Title, w.Status.Now, parent)
	}

	if n == 0 {
		b.WriteString("(none)\n")
	}

	b.WriteString("\nWhat waits on the owner:\n")

	m := 0

	for _, t := range s.Todo {
		if t.Decided() {
			continue
		}

		m++
		about := ""
		if t.Work != "" {
			about = " (work " + t.Crew + "/" + t.Work + ")"
		}

		fmt.Fprintf(&b, "- %s/%s%s: %s%s\n", t.Crew, t.ID, about, firstOf(t.Title, t.Text), recOf(t))
	}

	if m == 0 {
		b.WriteString("(nothing)\n")
	}

	if open != nil {
		raw, _ := json.Marshal(open)
		fmt.Fprintf(&b, "\nThe work the owner has open now (%s/%s), as its page has it:\n%s\n", open.Crew, open.Work.ID, raw)
	}

	if len(in.History) > 0 {
		b.WriteString("\nThe talk so far (oldest first):\n")

		for _, l := range in.History {
			fmt.Fprintf(&b, "%s: %s\n", l.Who, l.Text)
		}
	}

	fmt.Fprintf(&b, "\nThe owner now: %s\n", in.Text)

	return b.String()
}

func recOf(t todolist.Item) string {
	if t.Rec == "" {
		return ""
	}

	return " — recommended: " + t.Rec
}

// talk answers one message.
func (a *app) talk(ctx context.Context, in talkIn, s board.Snapshot, lang string) (talkOut, error) {
	out := talkOut{Done: []string{}, Failed: []string{}}

	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		return out, errors.New("say something")
	}

	if len(in.History) > talkHistory {
		in.History = in.History[len(in.History)-talkHistory:]
	}

	for i := range in.History {
		in.History[i].Text = txt.ClipRunes(in.History[i].Text, talkLine)
	}

	var open *board.WorkPage

	if in.Crew != "" && in.ID != "" {
		if c, err := a.crewApp(in.Crew); err == nil {
			if p, err := c.workPage(in.Crew, in.ID, s.Works); err == nil {
				open = &p
			}
		}
	}

	dir, err := os.MkdirTemp("", "zmina-talk-")
	if err != nil {
		return out, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	raw, err := talkSeat(a.explainNamespace())(ctx, dir, talkPrompt(in, s, open, lang), talkSchema, talkBudget)
	if err != nil {
		return out, err
	}

	var ans lesson.Answer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return out, fmt.Errorf("the model's answer does not read: %w", err)
	}

	if ans.IsError || len(ans.Plan) == 0 {
		return out, errors.New("the model gave no answer: " + ans.Subtype)
	}

	var said struct {
		Reply   string       `json:"reply"`
		Actions []talkAction `json:"actions"`
	}

	if err := json.Unmarshal(ans.Plan, &said); err != nil {
		return out, fmt.Errorf("the model's answer does not read: %w", err)
	}

	out.Reply = said.Reply

	paths := map[string]string{}
	for _, c := range uiCrews(a.extraCrew()) {
		paths[c.Key] = c.Path
	}

	for i, x := range said.Actions {
		if i == talkActions {
			out.Failed = append(out.Failed, fmt.Sprintf("%d more not done: one message takes %d at most", len(said.Actions)-i, talkActions))

			break
		}

		path, ok := paths[x.Crew]
		if !ok {
			out.Failed = append(out.Failed, fmt.Sprintf("%s: %s is no crew of this machine", x.Op, x.Crew))

			continue
		}

		args, err := talkArgs(x)
		if err != nil {
			out.Failed = append(out.Failed, err.Error())

			continue
		}

		line, err := talkRun(ctx, path, args...)
		if err != nil {
			out.Failed = append(out.Failed, x.Op+": "+err.Error())

			continue
		}

		out.Done = append(out.Done, line)
	}

	return out, nil
}

// uiTalkRoute adds the talker: POST /api/talk.
func (a *app) uiTalkRoute(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("POST /api/talk", func(w http.ResponseWriter, r *http.Request) {
		var in talkIn
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		var s board.Snapshot
		_ = json.Unmarshal(shared(), &s)

		owner := ""
		for _, c := range s.Crews {
			if c.OwnerLang != "" {
				owner = c.OwnerLang

				break
			}
		}

		out, err := a.talk(r.Context(), in, s, explainLang(owner, r))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)

			return
		}

		writeJSON(w, out)
	})
}
