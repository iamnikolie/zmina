package cockpit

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
	"github.com/iamnikolie/zmina/internal/localnode"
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

// talk answers one message.
func (a *area) talk(ctx context.Context, in board.TalkIn, s board.Snapshot, lang string) (board.TalkOut, error) {
	out := board.TalkOut{Done: []string{}, Failed: []string{}}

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
		if c, err := a.crewArea(in.Crew); err == nil {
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

	raw, err := talkSeat(a.explainNamespace())(ctx, dir, board.TalkPrompt(in, s, open, lang), talkSchema, talkBudget)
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
		Reply   string             `json:"reply"`
		Actions []board.TalkAction `json:"actions"`
	}

	if err := json.Unmarshal(ans.Plan, &said); err != nil {
		return out, fmt.Errorf("the model's answer does not read: %w", err)
	}

	out.Reply = said.Reply

	paths := map[string]string{}
	for _, c := range localnode.LocalCrews(a.ExtraCrew()) {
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

		args, err := board.TalkArgs(x)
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
func (a *area) uiTalkRoute(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("POST /api/talk", func(w http.ResponseWriter, r *http.Request) {
		var in board.TalkIn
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
