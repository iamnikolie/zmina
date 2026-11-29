package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/crew"
)

// What the hub asks of a crew besides its spool: its pulse (/status) and a line to its dispatcher (/d). Each runs on the
// crew's machine, by the same function both ways: in the hub for a crew of this machine, in `remote` for a crew reached
// from afar, so the checks are the same wherever it runs. Nothing the owner wrote is ever a word of a command line: the
// text of a /d is one argument after "--", and reaches the far side on stdin.

// Status is a crew's pulse: the ticker's line of zmina ls, as it says it, and its roles as zmina ls --json says them.
type Status struct {
	Ticker string       `json:"ticker"`
	Roles  []RoleStatus `json:"roles"`
}

// RoleStatus is what /status shows of a role, read from zmina ls --json (what else it says is not read).
type RoleStatus struct {
	Role       string    `json:"role"`
	State      string    `json:"state"`
	Status     string    `json:"status,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	Context    int       `json:"context,omitempty"`
	ContextMax int       `json:"context_max,omitempty"`
	Tasks      []string  `json:"tasks,omitempty"`
	// Prompt, Dialog and WaitingFor say a role waits on a question on its screen (zmina's own reading of it): /todo lists
	// it, whoever was told of it, so a question told to another hub, or whose card did not come, is not out of sight.
	Prompt     bool        `json:"prompt,omitempty"`
	Dialog     *RoleDialog `json:"dialog,omitempty"`
	WaitingFor string      `json:"waiting_for,omitempty"`
}

// RoleDialog is the question on a role's screen, as zmina ls --json says it (what else it says is not read): ID is its
// fingerprint, which a dialog event's id carries (role:fingerprint:nonce); empty when it does not read as one.
type RoleDialog struct {
	ID       string `json:"id"`
	Question string `json:"question"`
}

var fingerprintRe = regexp.MustCompile(`^[0-9a-f]{1,64}$`)

// waits says whether a role stands on a question on its screen.
func (r RoleStatus) waits() bool { return r.State == "up" && (r.Prompt || r.WaitingFor != "") }

// rolesMax is the most roles a crew's pulse carries.
const rolesMax = 200

// crewStatus reads the pulse of the crew of crewFile, on its machine.
func crewStatus(ctx context.Context, run runner, crewFile string) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	out, code, err := run(ctx, []string{"zmina", "--crew", crewFile, "ls", "--json"}, nil, nil)
	if err != nil {
		return Status{}, err
	}

	if code != 0 {
		return Status{}, fmt.Errorf("zmina ls: exit %d: %s", code, firstLine(out))
	}

	var st Status
	if err := json.Unmarshal(out, &st.Roles); err != nil {
		return Status{}, fmt.Errorf("zmina ls --json does not read: %w", err)
	}

	if len(st.Roles) > rolesMax {
		st.Roles = st.Roles[:rolesMax]
	}

	for i := range st.Roles {
		if d := st.Roles[i].Dialog; d != nil {
			d.Question = cutRunes(oneLine(d.Question), 300)
			if !fingerprintRe.MatchString(d.ID) {
				d.ID = ""
			}
		}
	}

	// The ticker's line is the first of zmina ls, said as it is; a zmina that has none says nothing of it.
	if out, code, err := run(ctx, []string{"zmina", "--crew", crewFile, "ls"}, nil, nil); err == nil && code == 0 {
		if l := firstLine(out); strings.HasPrefix(l, "ticker:") {
			st.Ticker = cutRunes(l, 160)
		}
	}

	return st, nil
}

// dispatchMax is the longest /d text, in characters.
const dispatchMax = 2000

// oneLine folds a text to one line: control characters dropped, runs of white space one space.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), r == utf8.RuneError:
			return -1
		}

		return r
	}, s)

	return strings.Join(strings.Fields(s), " ")
}

// checkDispatch is a /d text as the owner may send it: one line, not empty, at most dispatchMax characters. It returns the
// text folded.
func checkDispatch(text string) (string, error) {
	t := oneLine(text)

	switch n := utf8.RuneCountInString(t); {
	case n == 0:
		return "", errors.New("пустой текст")
	case n > dispatchMax:
		return "", fmt.Errorf("длиннее %d знаков (%d)", dispatchMax, n)
	}

	return t, nil
}

// crewDispatch gives the owner's line to the dispatcher of the crew of crewFile, on its machine: zmina send --when-idle,
// from no role, so it is the owner's own line (it goes now when the dispatcher can take it, else it waits for it). The
// dispatcher is the crew file's, never a word of the text. It returns what zmina said.
func crewDispatch(ctx context.Context, run runner, crewFile, text string) (string, error) {
	t, err := checkDispatch(text)
	if err != nil {
		return "", err
	}

	c, err := crew.Load(crewFile)
	if err != nil {
		return "", fmt.Errorf("crew file: %w", err)
	}

	if !roleRe.MatchString(c.Dispatcher) {
		return "", fmt.Errorf("the crew's dispatcher %q is not a role's name", c.Dispatcher)
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, code, err := run(ctx, []string{"zmina", "--crew", crewFile, "send", "--when-idle", "--", c.Dispatcher, t}, nil, nil)
	if ctx.Err() != nil {
		return "", errUncertain{"zmina send не кончился вовремя: " + cmp.Or(firstLine(out), ctx.Err().Error())}
	}

	if err != nil {
		return "", err
	}

	if code < 0 {
		return "", errUncertain{"zmina send оборван, не кончившись: " + cmp.Or(firstLine(out), "убит сигналом")}
	}

	if code != 0 {
		return "", errors.New(cmp.Or(firstLine(out), fmt.Sprintf("zmina send: exit %d", code)))
	}

	return firstLine(out), nil
}

// status reads the pulse of crew cc: here, or on its machine.
func (s *state) status(ctx context.Context, cc CrewConf) (Status, error) {
	if !cc.remote() {
		return crewStatus(ctx, s.run, cc.Crew)
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, code, err := s.remoteCall(ctx, cc, "status", nil, nil)
	if err != nil {
		return Status{}, err
	}

	if code != 0 {
		return Status{}, fmt.Errorf("exit %d: %s", code, firstLine(out))
	}

	var st Status
	if err := json.Unmarshal(out, &st); err != nil {
		return Status{}, fmt.Errorf("с той машины пришло не то: %w", err)
	}

	return st, nil
}

// dispatch gives the owner's line to crew cc's dispatcher: here, or on its machine. It says whether it went, and what
// zmina said.
func (s *state) dispatch(ctx context.Context, cc CrewConf, text string) (outcome, string) {
	if !cc.remote() {
		said, err := crewDispatch(ctx, s.run, cc.Crew, text)

		switch {
		case isUncertain(err):
			return unknown, err.Error()
		case err != nil:
			return notDone, err.Error()
		}

		return done, said
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	return s.remoteWrite(ctx, cc, "d", writeReq{Text: text}, writeKey("d", cc.Crew, text))
}

// outcome is what came of a write the owner asked for.
type outcome int

const (
	// notDone: surely not done (not sent, refused unrun, or failed by zmina's own word); asking again is safe.
	notDone outcome = iota
	// done: done, by the far side's word.
	done
	// unknown: it went, and no word of what came of it came back; it may have been done.
	unknown
)

func (o outcome) String() string {
	switch o {
	case done:
		return "done"
	case unknown:
		return "unknown"
	}

	return "not done"
}
