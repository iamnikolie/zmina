package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// The caller's side of the owner's write to a work of another node's crew (docs/far-work-writes.md, section 3): work done, drop and
// reopen take <node>/<crew>/W-n or <node>/<crew> W-n. A work of this node stays the local verb's. Any other goes as a work/act the
// owner's key signs, over the mesh session to the peer's address, never as a far command line: only the owner's node holds that key,
// and only the owner's own console, or a role with his yes to an ask about that work, may have it signed.

// workTarget reads the work a write verb names: ok false for a work of this node, whose crew it aims this run at (a <crew>/W-n of a crew
// here, or <node>/<crew>/W-n of this node), with its id; ok true and the ref for a work of another node.
func (a *app) workTarget(args []string) (ref work.Ref, far bool, err error) {
	switch len(args) {
	case 1:
		if ref, err = work.ParseRef(args[0]); err != nil {
			return work.Ref{}, false, err
		}
	case 2:
		ad, rest, ok, err := splitAddress(args)
		if err != nil || !ok {
			return work.Ref{}, false, errors.New("want <id>, <node>/<crew>/<id> or <node>/<crew> <id>")
		}

		id := work.Normalize(rest[0])
		if !work.ValidID(id) {
			return work.Ref{}, false, fmt.Errorf("work %q: W-<n>", rest[0])
		}

		ref = work.Ref{Node: ad.Node, Crew: ad.Crew, ID: id}
	default:
		return work.Ref{}, false, errors.New("want <id>, <node>/<crew>/<id> or <node>/<crew> <id>")
	}

	if ref.Crew == "" {
		return ref, false, nil
	}

	if ref.Node != "" {
		me, err := openNode()
		if err != nil {
			return work.Ref{}, false, fmt.Errorf("%s: this machine is no node (zmina node init): %w", ref, err)
		}

		if ref.Node != me.Name {
			return ref, true, nil
		}
	}

	c, err := localCrew(ref.Crew)
	if err != nil {
		return work.Ref{}, false, fmt.Errorf("%s: %w", ref, err)
	}

	a.crew = c.Path

	return ref, false, nil
}

// farWorkWrite is work done, drop or reopen on a work of another node's crew: the caller's checks, the signed request, the receipt
// line and the work-far event in this crew's log.
func (a *app) farWorkWrite(ref work.Ref, action, note, yes string) error {
	what := fmt.Sprintf("zmina work %s %s", action, ref)

	me, err := openNode()
	if err != nil {
		return fmt.Errorf("%s: this machine is no node (zmina node init): %w", ref, err)
	}

	if !me.HoldsOwnerKey() {
		return fmt.Errorf("a work of another node's crew is closed with the owner's key, which only the owner's node holds: run it there, "+
			"or ask that crew's dispatcher: zmina send %s/%s \"<what and why>\"", ref.Node, ref.Crew)
	}

	req := mesh.TerminalRequest{Crew: ref.Crew, ID: ref.ID, Action: action, Text: strings.TrimSpace(note)}

	if err := a.readState(func(s *shift.Shift) error {
		var err error

		req.Session, err = a.farWorkCaller(s, what, ref, yes != "")
		if err != nil || yes == "" {
			return err
		}

		ask, err := askStore(s.Crew).Get(strings.TrimSpace(yes))
		if err != nil {
			return err
		}

		if err := farYes(ref, ask, taskStore(s.Crew), eventLog(s.Crew)); err != nil {
			return err
		}

		req.Yes, req.Answer = ask.ID, mesh.WorkAnswer(ask.Answer)

		return nil
	}); err != nil {
		return err
	}

	if _, err := peerAddr(me, ref.Node); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), peerActTimeout)
	defer cancel()

	res, err := me.WorkAct(ctx, a.meshTransport(), ref.Node, req)

	var none *mesh.WorkNoReceipt

	switch {
	case errors.As(err, &none):
		return fmt.Errorf("sent to %s, no receipt: see zmina work show %s/%s %s; running it again is safe (%v)", ref.Node, ref.Node,
			ref.Crew, ref.ID, none.Err)
	case err != nil:
		return err
	}

	state := res.State
	if res.Already {
		state += " already"
	}

	fmt.Fprintf(a.out, "%s · %s · %s (receipt from %s)\n", ref, state, res.Title, ref.Node)

	line := fmt.Sprintf("%s %s, receipt from %s", ref, farWorkWord(action, res.Already), ref.Node)
	if req.Yes != "" {
		line += fmt.Sprintf(", on the owner's yes (%s)", req.Yes)
	}

	if err := a.withState(func(s *shift.Shift) error {
		s.Log("", "work-far", ref.String(), line)

		return nil
	}); err != nil {
		return fmt.Errorf("%s did it, but this crew's log did not take its event: %w", ref.Node, err)
	}

	return nil
}

// farWorkCaller is who asks on the owner's node, as the request names the session, or why this session may not have the owner's key
// signed for a work of another node: the owner's own console (rule a: no role, no crew's session, the owner's hand), or a role or a
// crew's session that carries his yes (rule b, checked by its caller).
func (a *app) farWorkCaller(s *shift.Shift, what string, ref work.Ref, yes bool) (string, error) {
	role := os.Getenv("ZMINA_ROLE")
	if role == "" && s.By != "hand" && s.By != shift.ActorCodexThread {
		role = s.By
	}

	home := os.Getenv("ZMINA_CREW")

	if !yes {
		switch {
		case role != "":
			return "", fmt.Errorf("%s is the owner's: a role runs it only with his yes (zmina todo add --decide --work %s …, then --yes A-n)",
				what, ref)
		case home != "":
			return "", fmt.Errorf("this session is crew %s's, not the owner's console: run it from the cockpit seat or a plain terminal, "+
				"or with --yes A-n", crewKeyAt(crew.ExpandHome(home)))
		}

		if err := a.ownerHandIn(s, what); err != nil {
			return "", codexThreadHint(s, err)
		}
	}

	// The yes is read from this session's own ledger: a session of one crew working another's files reads an ask that is not its own.
	if e := a.entered(); yes && e != "" {
		return "", fmt.Errorf("--yes is an ask of this session's own crew, and this session (%s) works crew %s: run it without --crew or "+
			"--config", e, a.crewKey())
	}

	switch {
	case role != "":
		return fmt.Sprintf("role %s of crew %s", role, a.crewKey()), nil
	case home != "":
		return "session of crew " + a.crewKey(), nil
	case s.By == shift.ActorCodexThread:
		return "session " + shift.ActorCodexThread, nil
	case os.Getenv("ZMINA_SEAT") != "":
		return "seat " + os.Getenv("ZMINA_SEAT"), nil
	}

	return "terminal", nil
}

// farYes checks that ask is the owner's own yes for a write to the far work ref (rule b): about that work (the ask's, or a work of its
// task), closed with yes or his words by the owner himself (his hand, the cockpit, a plugin in his voice; not entered by a session of
// another crew), and not spent on a write already.
func farYes(ref work.Ref, ask asks.Ask, tasks *task.Store, log *events.Log) error {
	about := ask.Work != "" && work.SameRef(ask.Work, ref.String())
	if !about && ask.Task != "" {
		if t, err := tasks.Get(ask.Task); err == nil {
			for _, r := range t.Works {
				about = about || work.SameRef(r, ref.String())
			}
		}
	}

	switch {
	case !about:
		return fmt.Errorf("%s is not about %s", ask.ID, ref)
	case ask.Open():
		return fmt.Errorf("%s is not answered yet", ask.ID)
	case ask.State != asks.Yes && ask.State != asks.Answered:
		return fmt.Errorf("%s was closed as %s, not a yes", ask.ID, ask.State)
	}

	if _, entered, ok := strings.Cut(ask.ClosedBy, ", entered by "); ok {
		return fmt.Errorf("%s was entered by %s, not the owner's own answer", ask.ID, entered)
	}

	if by := ask.ClosedBy; by != "owner" && by != "ui" && !strings.HasPrefix(by, "plugin ") {
		return fmt.Errorf("%s was answered by %s, not by the owner", ask.ID, orText(by, "zmina"))
	}

	evs, err := log.Read(events.Filter{Since: ask.Created})
	if err != nil {
		return err
	}

	for _, e := range evs {
		m := farSpent.FindStringSubmatch(e.Detail)
		if e.Event == "work-far" && m != nil && m[3] == ask.ID {
			return fmt.Errorf("%s was the yes for %s %s already: one yes, one write; ask again", ask.ID, m[1], farWorkAction[m[2]])
		}
	}

	return nil
}

// farSpent reads a work-far event's line: the far work, what was done to it, and the yes it was done on.
var farSpent = regexp.MustCompile(`^(\S+) (done|dropped|reopened)(?: already)?, receipt from \S+, on the owner's yes \((A-\d+)\)$`)

// farWorkAction is the verb of a work-far event's word.
var farWorkAction = map[string]string{"done": mesh.WorkDone, "dropped": mesh.WorkDrop, "reopened": mesh.WorkReopen}

// farWorkWord is a work-far event's word for what was done: done, dropped, reopened, and already when the work was so before.
func farWorkWord(action string, already bool) string {
	w := map[string]string{mesh.WorkDone: "done", mesh.WorkDrop: "dropped", mesh.WorkReopen: "reopened"}[action]
	if already {
		w += " already"
	}

	return w
}
