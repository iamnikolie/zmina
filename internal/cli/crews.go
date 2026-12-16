package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/word"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
)

// A run aimed at another crew of this node.

// Aimed is this run of the command line aimed at one crew file: its output, verb and shift seams, wired as cmd wires
// a run (Wire), errors dropped.
func (a *App) Aimed(path string) *App {
	run := &App{Out: a.Out, Err: io.Discard, CrewFile: path, Verb: a.Verb, ShiftSeams: a.ShiftSeams, Root: a.Root, Wire: a.Wire}
	if a.Wire != nil {
		a.Wire(run)
	}

	return run
}

// CrewRun resolves a page call's crew key to one of the crews found, never to a path the page names.
func (a *App) CrewRun(key string) (*App, error) {
	for _, c := range LocalCrews(a.ExtraCrew()) {
		if c.Key == key {
			return a.Aimed(c.Path), nil
		}
	}

	return nil, fmt.Errorf("no crew %q", key)
}

// ExtraCrew is a crew file named on the command line or in $ZMINA_CREW, besides the ones under ~/.zmina.
func (a *App) ExtraCrew() string {
	if a.CrewFile != "" {
		return crew.ExpandHome(a.CrewFile)
	}

	if a.Config != "" {
		return crew.ConfigPath(a.Config)
	}

	return os.Getenv("ZMINA_CREW")
}

// OpenNode is this machine's node, telling its peers how its crews stand in every hello.
func OpenNode() (*mesh.Node, error) {
	n, err := mesh.Open(MeshDir())
	if err != nil {
		return nil, err
	}

	n.Health = CrewHealth
	n.Orgs = func() []mesh.OrgRev { return HeldOrgRevs(n.Owner) }
	n.OrgHold = func(e mesh.Envelope) string { return OrgLineHold(n, e) }

	return n, nil
}

// CrewHealth is how every crew of this node stands, from its crew file and state; a crew that does not read is left
// out, which says nothing about it.
func CrewHealth() []mesh.CrewHealth {
	out := []mesh.CrewHealth{}

	for _, c := range LocalCrews("") {
		if h, ok := HealthOf(c); ok {
			out = append(out, h)
		}
	}

	return out
}

func HealthOf(c usage.Crew) (mesh.CrewHealth, bool) {
	// The crew file alone: what a peer is told is of the file every node holds, never of this node's temporary roles.
	cr, err := crew.LoadFile(c.Path)
	if err != nil {
		return mesh.CrewHealth{}, false
	}

	st, err := shift.Read(cr.StateDir())
	if err != nil {
		return mesh.CrewHealth{}, false
	}

	now := time.Now()
	h := mesh.CrewHealth{Crew: c.Key, TickAge: -1, Retired: cr.IsRetired(), MovedTo: cr.MovedTo}

	if !st.LastTick.IsZero() {
		h.TickAge = max(int64(now.Sub(st.LastTick).Seconds()), 0)
	}

	if !st.Stopped.IsZero() {
		h.Stopped = max(int64(now.Sub(st.Stopped).Seconds()), 1)
	}

	// Only a crew whose file declares nodes: tells its file's sum and the roles it has up: for any other crew the hello is
	// what it always was. The file is one for every node there, so a peer's sum that differs is drift, and a role up on two
	// nodes is the split brain placement exists to prevent.
	if cr.Spread() {
		h.Sum = cr.Sum()

		for _, name := range cr.Names() {
			if rs := st.Roles[name]; name != cr.Dispatcher && rs != nil && rs.Up {
				h.Held = append(h.Held, name)
			}
		}

		// The holder records of its roaming roles, so a peer that missed a hop takes the later one. A crew with no roaming
		// role tells none, and its hello is what it was.
		for _, name := range cr.Roaming() {
			if hr := cr.HolderOf(cr.Roles[name]); hr.Node != "" {
				h.Roam = append(h.Roam, mesh.RoamHolder{Role: name, Holder: hr.Node, Epoch: hr.Epoch, Hop: hr.Hop})
			}
		}
	}

	return h, true
}

// WarnStanding tells whoever reads a crew's ledger, on stderr, that it is retired or stood still.
func (a *App) WarnStanding(s *shift.Shift) {
	if n := s.Standing(); n != "" {
		fmt.Fprintln(a.Err, "zmina: warning:", n)
	}
}

// AcrossLine is a line, or a request for a task, queued for a role on another node, to hand over once the crew lock is let
// go.
type AcrossLine struct {
	Me   *mesh.Node
	Env  mesh.Envelope
	Rec  message.CrewLineOut
	Node string
	// Space are the files of the organization's shared space a line between crews names, at their revisions.
	Space []space.Ref
}

// AcrossOf checks a line or a task (what: "a line to it", "a task for it") from the calling role to role's copy on node
// (role@node; "" for the node its bare name means, as the crew file places it on another node) may go. nil, nil when it is
// not one that crosses (a crew that is not spread, or that this machine runs nothing of, the dispatcher, a role the file
// does not have, a node that does not run it): the caller refuses it as before.
func (a *App) AcrossOf(s *shift.Shift, role, node, what string) (*AcrossFrom, error) {
	r, err := s.Role(role)
	if err != nil || !s.Crew.Spread() || !s.Crew.Runs() || r.Name == s.Crew.Dispatcher {
		return nil, nil
	}

	if node == "" {
		node = s.Crew.PlacementOf(r)
	}

	if !s.Crew.HasNode(node) || node == s.Crew.Here || !s.Crew.PlacedOn(r, node) {
		return nil, nil
	}

	// The owner's hand, or a role not placed here: refused with the command that does reach the seat there.
	if fr, err := s.Role(s.By); err != nil || !s.Crew.PlacedHere(fr) {
		return nil, fmt.Errorf("%s is placed on %s: %s goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none; the owner reaches it with zmina attach %s %s", role, node, what, s.By,
			mesh.Address{Node: node, Crew: a.CrewKey()}, role)
	}

	return a.AcrossFromHere(s, node, role+" is placed on "+node, what)
}

// AcrossFromHere is where a typed body to node goes from: the calling role, which has to be a role of this crew placed here, and
// this crew registered here under its name. head opens a refusal ("analyst is placed on beta").
func (a *App) AcrossFromHere(s *shift.Shift, node, head, what string) (*AcrossFrom, error) {
	// Only a role writes to a role: the receiver checks the role it is written by is placed on this node.
	from := s.By

	fr, err := s.Role(from)
	if err != nil || !s.Crew.PlacedHere(fr) {
		return nil, fmt.Errorf("%s: %s goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none; the owner talks to it through zmina attach there", head, what, from)
	}

	// The receipts and the answer come back to the crew the address names: that has to be this crew file, registered here
	// under that name, never a name taken from the file's own name or another crew's.
	key := a.CrewKey()
	if reg, err := LocalCrew(key); err != nil || !SameFile(reg.Path, s.Crew.Path) {
		return nil, fmt.Errorf("%s: %s goes from a crew registered on this node, and %s is not one "+
			"(its answer and receipts come back to the crew of that name here); register it as ~/.zmina/<name>/crew.yaml",
			head, what, s.Crew.Path)
	}

	me, err := OpenNode()
	if err != nil {
		return nil, err
	}

	return &AcrossFrom{Me: me, Node: node, Key: key, From: from}, nil
}

// QueueAcross writes a typed body of kind with payload from x's role to role, keeps its record (head and about are what
// the record shows of it), then queues its envelope: the record first, so its receipts have one to land on.
func (a *App) QueueAcross(s *shift.Shift, x *AcrossFrom, role, kind string, payload any, head, about string) (*AcrossLine, error) {
	me := x.Me
	to := mesh.Address{Node: x.Node, Crew: x.Key}
	now := s.Now()

	rid, err := mesh.NewRequestID(me.Name, now)
	if err != nil {
		return nil, err
	}

	b, err := mesh.NewCrewBody(kind, rid, x.From, role, "", payload)
	if err != nil {
		return nil, err
	}

	b.Roam = RoamOf(s.Crew, role)

	e, err := me.NewCrewEnvelope(x.Key, to, b, now)
	if err != nil {
		return nil, err
	}

	if peer := PeerOf(me, x.Node); len(e.Body) > peer.Takes() {
		return nil, fmt.Errorf("%d bytes: %s takes at most %d%s", len(e.Body), x.Node, peer.Takes(), OlderPeer(peer))
	}

	rec := message.CrewLineOut{RequestID: rid, Envelope: e.ID, From: mesh.Address{Node: me.Name, Crew: x.Key}.String(),
		FromRole: x.From, To: to.String(), ToRole: role, Task: about, Head: TellHead(head), Sent: now.UTC()}
	if kind != mesh.KindCrewLine {
		rec.Kind = kind
	}

	store := CrewLineStore(s.Crew)
	if err := store.PruneOut(now, message.CrewLineKeep); err != nil {
		return nil, err
	}

	if err := store.SaveOut(rec); err != nil {
		return nil, err
	}

	if err := me.Queue(e); err != nil {
		return nil, err
	}

	return &AcrossLine{Me: me, Env: e, Rec: rec, Node: x.Node}, nil
}

// SameFile reports whether two paths name one file: the same path, or the same file through a link.
func SameFile(x, y string) bool {
	if SamePath(x, y) {
		return true
	}

	fx, err1 := os.Stat(x)
	fy, err2 := os.Stat(y)

	return err1 == nil && err2 == nil && os.SameFile(fx, fy)
}

// RoamOf is the holder record of role that goes on a body for it, nil when the role does not roam: the receiver takes it
// when it is later than its own.
func RoamOf(c *crew.Crew, role string) *mesh.RoamHolder {
	r := c.Roles[c.Canonical(role)]
	if !c.Roams(r) {
		return nil
	}

	h := c.HolderOf(r)
	if h.Node == "" {
		return nil
	}

	return &mesh.RoamHolder{Role: role, Holder: h.Node, Epoch: h.Epoch, Hop: h.Hop}
}

// RepeatWait is how long todo add waits for the far nodes of the organization while it checks a question against the
// owner's word: a node that has not answered by then is not read, and the question is asked.
const RepeatWait = 10 * time.Second

func SaidStore(c *crew.Crew) word.Store { return word.Store{Dir: c.Layout().Words()} }

// SaidHere is the owner's word in the crew of file on this node: its records and his answers on its todo.
func (a *App) SaidHere(file string) (out []word.Said, problems []string, err error) {
	// What reading a crew says on the way (a state that does not read) is a line of the list, never the asker's stderr.
	var said bytes.Buffer

	sub := a.Copy()
	sub.CrewFile, sub.Config, sub.Err = file, "", &said

	defer func() {
		for _, l := range strings.Split(said.String(), "\n") {
			if l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "zmina:")); l != "" {
				problems = append(problems, l)
			}
		}
	}()

	err = sub.ReadState(func(s *shift.Shift) error {
		words, bad, err := SaidStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		all, badAsks, err := AskStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		problems = append(bad, badAsks...)

		for _, w := range words {
			out = append(out, word.FromWord(w, s.Crew.Name))
		}

		for _, it := range all {
			if said, ok := word.FromAsk(it, s.Crew.Name); ok {
				out = append(out, said)
			}
		}

		return nil
	})

	return out, problems, err
}

// SaidOrg is the owner's word on every node of the organization this crew is a member of (a crew in none is one of its
// own), each read where zmina <org> asks reads it: the places here from their files, the far ones over the owner's command
// line to their node (said ls --here --json there) within ctx. problems name what was not read, or not read whole.
func (a *App) SaidOrg(ctx context.Context) (out []word.Said, problems []string) {
	o := a.OwnOrg()

	type got struct {
		said     []word.Said
		problems []string
		err      error
	}

	read := orgops.AtPlaces(o.Places, func(p orgops.Place) (g got) {
		switch {
		case p.Err != nil:
			g.err = p.Err
		case p.File != "":
			g.said, g.problems, g.err = a.SaidHere(p.File)
		default:
			var list struct {
				Said     []word.Said `json:"said"`
				Complete *bool       `json:"complete"`
				Problems []string    `json:"problems"`
			}

			ask, err := FarAskCtx(ctx, o.Me, p)
			if err == nil {
				err = ask(&list, "said", "ls", "--here", "--json")
			}

			g.said, g.problems, g.err = list.Said, list.Problems, err
		}

		for i := range g.said {
			g.said[i].Crew, g.said[i].Node = p.Crew, p.Node
		}

		return g
	})

	labels := o.Labels()

	for i, g := range read {
		out = append(out, g.said...)

		switch {
		case g.err != nil:
			problems = append(problems, labels[i]+" not read: "+g.err.Error())
		case len(g.problems) > 0:
			problems = append(problems, labels[i]+" not all read: "+strings.Join(g.problems, "; "))
		}
	}

	return out, problems
}

// OwnOrg is the organization the crew of this command is a member of, as zmina <org> reads it, with this crew's own file
// among its places whatever the declaration binds it to; a crew of no organization, or one not under ~/.zmina, is an
// organization of one on this node.
func (a *App) OwnOrg() OrgAt {
	path := a.CrewPath()

	n := NameIndex{}
	paths := n.Read()

	key := ""

	for k, files := range paths {
		if slices.ContainsFunc(files, func(f string) bool { return SamePath(f, path) }) {
			key = k
		}
	}

	name := key
	if o := n.MemberOrg(key); o != "" {
		name = o
	}

	o, err := OpenOrg(name)
	if key == "" || err != nil {
		o = OrgAt{Name: cmp.Or(key, "here")}
		o.Me, _ = mesh.Open(MeshDir())
		o.Places = nil
	}

	if !slices.ContainsFunc(o.Places, func(p orgops.Place) bool { return p.File != "" && SamePath(p.File, path) }) {
		here := "here"
		if o.Me != nil {
			here = o.Me.Name
		}

		c := key
		if cr, err := crew.Load(path); err == nil && cr.Name != "" {
			c = cr.Name
		}

		o.Places = append([]orgops.Place{{Crew: cmp.Or(c, "here"), Node: here, File: path}}, o.Places...)
	}

	return o
}

// RepeatOf checks ask, a new question to the owner, against his word anywhere in the organization. A question on a topic
// (--about) he settled at most word.MaxAge ago is refused with his word, exit word.RefusedExit, and the asker is told it.
// One in nearly the same words as a question he answered is asked as usual: like is that answer, for a line beside it. A
// node not read in time is passed over: what was not read never refuses a question.
func (a *App) RepeatOf(ctx context.Context, ask asks.Ask, now time.Time) (like *word.Said, err error) {
	ctx, cancel := context.WithTimeout(ctx, RepeatWait)
	defer cancel()

	all, _ := a.SaidOrg(ctx)

	if l, ok := word.Like(ask.Text, all); ok {
		like = &l
	}

	s, ok := word.Repeat(ask.About, all, now)
	if !ok {
		return like, nil
	}

	where := s.Crew
	if s.Node != "" {
		where += " on " + s.Node
	}

	var what string

	if s.Kind == word.KindWord {
		what = fmt.Sprintf("not asked: the owner already said it (%s about «%s», heard by %s in %s, %s ago): «%s»", s.Ref,
			todoflow.Quoted(s.About, 120), txt.Dash(s.Role), where, txt.Age(now.Sub(s.At)), todoflow.Quoted(s.Words, 600))
	} else {
		what = fmt.Sprintf("not asked: the owner already answered it (%s about «%s» in %s, %s ago, «%s»): «%s»", s.Ref,
			todoflow.Quoted(s.About, 120), where, txt.Age(now.Sub(s.At)), todoflow.Quoted(s.Question, 200), todoflow.Quoted(s.Words, 600))
	}

	return nil, &ExitError{Code: word.RefusedExit, Msg: fmt.Sprintf("%s. His word on a topic holds for %d days. Go on by it; "+
		"if something changed since, ask again with --again \"<what changed>\"", what, int(word.MaxAge.Hours()/24))}
}

// LikeLine is the line the asker is told beside a question in nearly the same words as one the owner answered.
func LikeLine(l word.Said, loc *time.Location) string {
	where := l.Crew
	if l.Node != "" {
		where += " on " + l.Node
	}

	return fmt.Sprintf("he answered a question like this on %s: «%s» (%s in %s)", l.At.In(loc).Format("2006-01-02"),
		todoflow.Quoted(l.Words, 600), l.Ref, where)
}

// RejectedWhy is a refusal's reason without the word refused it starts with.
func RejectedWhy(reason string) string {
	return strings.TrimPrefix(reason, mesh.ErrRefused.Error()+": ")
}

// UpSettle is how long up waits before it says a resumed role is up: long enough for claude to refuse a conversation.
var UpSettle = 1500 * time.Millisecond

// DeadWhy is the last screen line of a role whose process has ended, empty while it runs.
func DeadWhy(s *shift.Shift, name string) string {
	for _, v := range s.Views() {
		if v.Role != name || v.State != shift.PresenceDead {
			continue
		}

		screen, _ := s.Tmux.Capture(name, 20)
		if l := shift.LastLine(screen); l != "" {
			return l
		}

		return "its process exited"
	}

	return ""
}

// DownRoles ends roles in three steps so the wait for /exit happens outside the lock: begin every down under it,
// wait up to ExitWait without it, then finish under it again. quietNotUp skips roles that were not up.
func (a *App) DownRoles(names func(s *shift.Shift) ([]string, error), o shift.DownOptions, quietNotUp, routine bool) error {
	var (
		begun, waitFor []string
		errs           []error
	)

	err := a.WithState(func(s *shift.Shift) error {
		list, err := names(s)
		if err != nil {
			return err
		}

		for _, n := range list {
			wait, err := s.BeginDown(n, o)
			if err != nil {
				if !quietNotUp || !errors.Is(err, shift.ErrNotUp) {
					errs = append(errs, err)
				}

				continue
			}

			// A down by a seat of the crew of a seat with no open task is a routine one, not a down on purpose (zmina down only).
			if routine {
				s.ReleaseRoutineDown(n)
			}

			begun = append(begun, n)
			if wait {
				waitFor = append(waitFor, n)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}

	if len(waitFor) > 0 {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone(waitFor, shift.ExitWait)
	}

	if len(begun) > 0 {
		err = a.WithState(func(s *shift.Shift) error {
			for _, n := range begun {
				if err := s.FinishDown(n); err != nil {
					errs = append(errs, err)

					continue
				}

				fmt.Fprintln(a.Out, n, "down")
			}

			return nil
		})
	}

	return errors.Join(append(errs, err)...)
}

// Restart ends a role and starts it again with opts, in three steps like downRoles so that the wait for /exit happens
// outside the lock: begin the down (with the record of the rotation it is), wait, then finish it and start the role in one hold
// of the lock. A role that is not up is only started. A fresh start of a role that holds tasks hands them to it.
func (a *App) Restart(name string, opts shift.UpOptions, clear bool) error {
	var (
		begun, wait bool
		claim       time.Time
	)

	err := a.WithState(func(s *shift.Shift) error {
		if _, err := s.Role(name); err != nil {
			return err
		}

		var err error

		wait, claim, err = s.BeginRotationDown(name, shift.KindManual, shift.DownOptions{Force: true, Clear: clear})

		switch {
		case errors.Is(err, shift.ErrNotUp):
			return nil
		case err != nil:
			return err
		}

		begun = true

		return nil
	})
	if err != nil {
		return err
	}

	if wait {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone([]string{name}, shift.ExitWait)
	}

	return a.WithState(func(s *shift.Shift) error {
		id := ""

		if begun {
			var err error

			if id, err = s.FinishRotationDown(name, claim); err != nil {
				return err
			}

			fmt.Fprintln(a.Out, name, "down")
		}

		err := s.StartRotation(name, id, opts, shift.KindManual)
		if err == nil || errors.Is(err, shift.ErrPartial) {
			// Up: a hand-out that failed is the error, and what was done is kept.
			fmt.Fprintln(a.Out, name, "restarted")
		}

		return err
	})
}
