package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
}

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
	if err != nil {
		return "", err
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
func (s *state) dispatch(ctx context.Context, cc CrewConf, text string) (bool, string) {
	if !cc.remote() {
		said, err := crewDispatch(ctx, s.run, cc.Crew, text)
		if err != nil {
			return false, err.Error()
		}

		return true, said
	}

	in, _ := json.Marshal(map[string]string{"text": text})

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	out, code, err := s.remoteCall(ctx, cc, "d", nil, in)
	if err != nil {
		return false, err.Error()
	}

	var r remoteReply
	if jerr := json.Unmarshal(out, &r); jerr != nil {
		return false, fmt.Sprintf("с той машины пришло не то (exit %d): %s", code, firstLine(out))
	}

	return r.OK, r.Said
}
