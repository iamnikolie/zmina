package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/work"
)

// localWorkAct is this node's side of the owner's write to a work of one of its crews from another node (work/act): done, drop
// or reopen, as the local verbs do, with who asked and from where kept in the work's closure and in its event. The mesh has checked
// that the owner signed the request for this node, that the node it names sent it, and its fields. Every check here comes before
// the one write, so a refusal leaves the crew as it was; the same verb on a work already in that state is a no-op, so a retry is safe.
func (a *app) localWorkAct(call mesh.WorkCall) (mesh.WorkActResult, error) {
	if err := mesh.CheckWorkCall(call); err != nil {
		return mesh.WorkActResult{}, err
	}

	path, keys := "", []string{}

	// By exact key among this node's own crews, as a push finds them: "" is no crew, and no name names the default by leaving it out.
	for _, c := range uiCrews("") {
		keys = append(keys, c.Key)

		if c.Key == call.Crew {
			path = c.Path
		}
	}

	if path == "" {
		return mesh.WorkActResult{}, fmt.Errorf("no crew %q on this node (crews: %s)", call.Crew, strings.Join(keys, ", "))
	}

	c := a.forCrew(path)

	var res mesh.WorkActResult

	err := c.withState(func(s *shift.Shift) error {
		s.By = "owner via " + call.From

		var err error

		res, err = farWorkAct(s, call)

		return err
	})

	return res, err
}

// farWorkAct checks the work and its state move and, when it moves, writes it and its event on s.
func farWorkAct(s *shift.Shift, call mesh.WorkCall) (mesh.WorkActResult, error) {
	store := workStore(s.Crew)

	w, err := store.Get(call.ID)
	if errors.Is(err, work.ErrNotFound) {
		return mesh.WorkActResult{}, fmt.Errorf("no work %s in crew %s", call.ID, call.Crew)
	}

	if err != nil {
		return mesh.WorkActResult{}, err
	}

	res := mesh.WorkActResult{Title: w.Title}

	if call.Action == mesh.WorkReopen {
		if w.State.Open() {
			res.State, res.Already, res.Line = string(w.State), true, fmt.Sprintf("%s is %s already", w.ID, w.State)

			return res, nil
		}

		w.State, w.Closed, w.Updated = work.Going, nil, s.Now()
		if err := store.Put(w); err != nil {
			return mesh.WorkActResult{}, err
		}

		line := "reopened, " + farBy(call)
		s.Log("", "work", w.ID, line)

		res.State, res.Line = string(work.Going), w.ID+" "+line

		return res, nil
	}

	st := work.Done
	if call.Action == mesh.WorkDrop {
		st = work.Dropped
	}

	switch {
	case w.State == st:
		res.State, res.Already, res.Line = string(st), true, fmt.Sprintf("%s %s already", w.ID, st)

		return res, nil
	case !w.State.Open():
		return mesh.WorkActResult{}, fmt.Errorf("%s is %s: reopen it first", w.ID, w.State)
	}

	w.State, w.Wait = st, nil
	w.Closed = &work.Closure{By: farCloser(call), At: s.Now(), State: st, Note: strings.TrimSpace(call.Note), From: call.From,
		Yes: call.Yes, Answer: call.Answer}
	w.Updated = s.Now()

	if err := store.Put(w); err != nil {
		return mesh.WorkActResult{}, err
	}

	line := string(st) + ", " + farBy(call) + noteSuffix(call.Note)
	s.Log("", "work", w.ID, line)

	res.State, res.Line = string(st), w.ID+" "+line

	return res, nil
}

// farSession is who asked on the owner's node as a closure and an event name it: "seat ui", "terminal", or a role's own words
// ("dispatcher of crew default") without the word role.
func farSession(call mesh.WorkCall) string {
	return strings.TrimPrefix(call.Session, "role ")
}

// farCloser is a closure's By for a write from another node: "owner via acme-mac (seat ui)", "owner via acme-mac (dispatcher of
// crew default, on A-12)".
func farCloser(call mesh.WorkCall) string {
	who := farSession(call)
	if call.Yes != "" {
		who += ", on " + call.Yes
	}

	return fmt.Sprintf("owner via %s (%s)", call.From, who)
}

// farBy is an event's words for who wrote: `by the owner from acme-mac (seat ui)`, or with the yes a role wrote on and the owner's
// words on it: `by the owner from acme-mac (dispatcher of crew default, on A-12: "drop it")`.
func farBy(call mesh.WorkCall) string {
	who := farSession(call)

	switch {
	case call.Yes != "" && call.Answer != "":
		who += fmt.Sprintf(", on %s: %q", call.Yes, call.Answer)
	case call.Yes != "":
		who += ", on " + call.Yes
	}

	return fmt.Sprintf("by the owner from %s (%s)", call.From, who)
}
