package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/roleproc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// ActAs makes a command a shared Codex seat's tool runs the seat's: such a tool runs in the App Server daemon's process, so
// it has no $ZMINA_ROLE and by() says hand, but it carries its thread ($CODEX_THREAD_ID), and the seat whose live
// conversation that is acts as itself (s.By). It needs the state, so it runs after the state is set, not in newShift. The
// environment wins: a command with $ZMINA_ROLE is that role. A thread that is no seat's live one (a child thread, the owner's
// own Codex) stays the owner's hand in a crew with no seat on the shared daemon, and acts as codex-thread in one that has: there it
// cannot be told from a seat whose record lags, and no seat's tool may pass for the owner's hand.
func (a *App) ActAs(s *shift.Shift) {
	if os.Getenv("ZMINA_ROLE") != "" {
		return
	}

	thread := os.Getenv("CODEX_THREAD_ID")
	if thread == "" {
		return
	}

	if seat := s.SeatOfSession(thread); seat != "" {
		s.By = seat

		return
	}

	// A crew with seats on the shared daemon cannot tell such a thread from the owner's by its environment: it acts as nobody's, not as the
	// owner's hand (shift.ActorCodexThread). A crew with none has no seat it could be, and its Codex is the owner's own.
	if s.HasSharedCodexSeat() {
		s.By = shift.ActorCodexThread
	}
}

// CodexThreadHint says, on a refusal to a command that acts as codex-thread, how the owner acts: from a plain shell, which has no
// Codex thread in its environment. Nothing for any other actor.
func CodexThreadHint(s *shift.Shift, err error) error {
	if err == nil || s.By != shift.ActorCodexThread {
		return err
	}

	return fmt.Errorf("%w (this command runs in a Codex session no seat of the crew owns, so it acts as %s and not as the owner: "+
		"what only the owner's hand or the dispatcher may do, run from a plain terminal)", err, shift.ActorCodexThread)
}

// CodexThreadWords is the hint of codexThreadHint for a refusal written by hand, empty for any other actor.
func CodexThreadWords(who string) string {
	if who != shift.ActorCodexThread {
		return ""
	}

	return " (a Codex session no seat of the crew owns acts as " + who + ", not as the owner: run it from a plain terminal)"
}

// Actor is who runs this command as the shift would know, for a check made before the state is read: $ZMINA_ROLE, else the owner's
// hand, and for a Codex session with neither, what actAs makes of its thread (a seat, or codex-thread). The state is only read. It names
// who acts and guards nothing: it falls back to the hand where the state does not read and asks the crew being worked alone, so what only
// the owner runs asks ownerHand.
func (a *App) Actor() string {
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return role
	}

	if os.Getenv("CODEX_THREAD_ID") == "" {
		return By()
	}

	who := By()

	if err := a.ReadState(func(s *shift.Shift) error { who = s.By; return nil }); err != nil {
		return By()
	}

	return who
}

// OwnerHand is nil when this command runs by the owner's hand, for what only he may do; it fails closed where actor falls back. A role is
// refused; a Codex session is the owner only when the crew and its state read and actAs makes it the hand (its thread is no seat's, and the
// crew has no seat on the shared daemon), and no other crew of this node could own it either (codexThreadOfNoCrew): the crew a command
// reads is the caller's pick (--crew, $ZMINA_CREW, the default), while what the owner's hand guards here is the node's. A crew or state
// that does not read tells nothing of the thread, so it is refused, and the owner acts from a plain terminal, which carries no thread.
// what names the command for the refusal.
func (a *App) OwnerHand(what string) error {
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return fmt.Errorf("%s is the owner's; a role (%s) does not run it", what, role)
	}

	if os.Getenv("CODEX_THREAD_ID") == "" {
		return nil
	}

	who := ""

	if err := a.ReadState(func(s *shift.Shift) error { who = s.By; return nil }); err != nil {
		return fmt.Errorf("%s is the owner's, and this Codex session cannot be told from a seat's while the crew or its state does not read (%v): "+
			"run it from a plain terminal", what, err)
	}

	return a.OwnerHandAs(who, what)
}

// OwnerHandIn is ownerHand for a command that holds the shift already (under withState or readState): s.By is what actAs made of this
// process over the crew being worked, so the state is not read again; every other crew of the node is asked as ownerHand asks it. A
// command that set s.By itself (the cockpit's "ui", the ticker) does not come here: this is the check of the process's own word.
func (a *App) OwnerHandIn(s *shift.Shift, what string) error {
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return fmt.Errorf("%s is the owner's; a role (%s) does not run it", what, role)
	}

	if os.Getenv("CODEX_THREAD_ID") == "" {
		return nil
	}

	return a.OwnerHandAs(s.By, what)
}

// OwnerHandAs is the end of ownerHand for a Codex session that actAs made who over the crew being worked: only the hand may be the owner,
// and only when no crew of the node could own its thread.
func (a *App) OwnerHandAs(who, what string) error {
	if who != "hand" {
		return fmt.Errorf("%s is the owner's; a role (%s) does not run it%s", what, who, CodexThreadWords(who))
	}

	return a.codexThreadOfNoCrew(what, os.Getenv("CODEX_THREAD_ID"))
}

// codexThreadOfNoCrew is nil when no crew of this node could own thread: every crew (LocalCrews, the one being worked among them) reads, file
// and state, and none has a seat on the shared Codex daemon. A tool of such a seat carries no $ZMINA_CREW and no $ZMINA_ROLE, so the crew
// it reads says nothing of whose it is: a seat of crew X that points --crew at crew Y, or runs in crew X while the default crew is read,
// would pass a check of that crew alone. A crew with a shared seat is refused whether or not one of its seats runs thread now (a child
// thread, or a seat whose record lags, cannot be told from the owner's own Codex); one that does not read is refused for what it may hold.
// Each crew is only read (crew.Load, shift.Read), as sharedSeatsAt does.
func (a *App) codexThreadOfNoCrew(what, thread string) error {
	for _, uc := range localnode.LocalCrews(a.CrewPath()) {
		// A crew file given by --crew outside ~/.zmina is named by its directory, as crewKeyAt names it, not by its file's name.
		uc.Key = CrewKeyAt(uc.Path)

		c, err := crew.Load(uc.Path)
		if err != nil {
			return fmt.Errorf("%s is the owner's, and this Codex session cannot be told from a seat's while crew %s does not read (%v): "+
				"run it from a plain terminal", what, uc.Key, err)
		}

		if _, err := shift.Read(c.StateDir()); err != nil {
			return fmt.Errorf("%s is the owner's, and this Codex session cannot be told from a seat's while the state of crew %s does not "+
				"read (%v): run it from a plain terminal", what, uc.Key, err)
		}

		if !(&shift.Shift{Crew: c}).HasSharedCodexSeat() {
			continue
		}

		if seats := a.SharedSeatsAt(uc.Path, thread); len(seats) > 0 {
			return fmt.Errorf("%s is the owner's; a role (%s of crew %s) does not run it", what, strings.Join(seats, " or "), uc.Key)
		}

		return fmt.Errorf("%s is the owner's; crew %s has seats on the shared Codex daemon, and a Codex session no seat owns cannot be told "+
			"from one of theirs: run it from a plain terminal", what, uc.Key)
	}

	return nil
}

// ActorOver is actor for a command still being set up over the crew c it has loaded (a shift is being built, so the state is not
// read yet): the shift actor's state read builds is built over c, so the crew file is not parsed again and its warnings are not said twice.
func (a *App) ActorOver(c *crew.Crew) string {
	a.CrewOnce = c
	defer func() { a.CrewOnce = nil }()

	return a.Actor()
}

// Entered names the session this command runs in when it is one of another crew, working this crew's files by hand (--crew,
// --config): its role and crew, "dispatcher of crew default", or "a session of crew default" with no role. A session of a
// crew is one zmina started, which has the crew's file in $ZMINA_CREW; a tool of a seat on the shared Codex daemon has neither
// variable, and is told by its thread (codexSeatElsewhere). A terminal with none of them (the owner's own) names nothing, nor
// does a session working its own crew.
func (a *App) Entered() string {
	home := os.Getenv("ZMINA_CREW")
	if home == "" {
		if os.Getenv("ZMINA_ROLE") != "" {
			return ""
		}

		return a.codexSeatElsewhere(os.Getenv("CODEX_THREAD_ID"))
	}

	if SamePath(crew.ExpandHome(home), a.CrewPath()) {
		return ""
	}

	key := CrewKeyAt(crew.ExpandHome(home))
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return role + " of crew " + key
	}

	return "a session of crew " + key
}

// codexSeatElsewhere names the seat of another crew a tool runs for when thread is the live conversation of a seat on the shared Codex
// daemon, "" when it is no other crew's. Such a tool runs in the daemon's process, with no $ZMINA_CREW and no $ZMINA_ROLE, so only its
// thread says whose it is. Every seat that runs it is counted, each on its own (shift.SharedSeatsOfSession), in one crew and across
// crews. The crew being worked is asked first: a thread that one of its own seats runs, or several, is that crew's own, and enters
// nothing, whatever another crew's record says of it. Then every other crew of this node is asked, all of them before any is named:
// exactly one seat in all gives "dev of crew default"; two or more, in one crew or in several, are said as such, "a seat of another
// crew, not told apart (dev of crew default or review of crew default)", never one of them as if it were sure, and still marked, so an
// agent's entry never passes for the owner's. A thread no crew's seat runs (the owner's own Codex) is nobody's, and enters as the
// owner's hand did before. Each crew is read by sharedSeatsAt, which writes nothing; a crew that cannot be read is taken to claim
// nothing.
func (a *App) codexSeatElsewhere(thread string) string {
	if thread == "" {
		return ""
	}

	own := a.CrewPath()
	if len(a.SharedSeatsAt(own, thread)) > 0 {
		return ""
	}

	var claims []string

	for _, c := range localnode.LocalCrews("") {
		if SamePath(c.Path, own) {
			continue
		}

		for _, seat := range a.SharedSeatsAt(c.Path, thread) {
			claims = append(claims, seat+" of crew "+c.Key)
		}
	}

	switch len(claims) {
	case 0:
		return ""
	case 1:
		return claims[0]
	default:
		return "a seat of another crew, not told apart (" + strings.Join(claims, " or ") + ")"
	}
}

// SharedSeatsAt is every seat on the shared Codex daemon of the crew whose file is at path that runs thread as its live conversation
// (shift.SharedSeatsOfSession): none for a crew whose file or state cannot be read. It is a look and nothing else: the crew file and
// the state are read as they are, never through loadCrew, readState or newShift (no crew-file history, no event, no notice of a
// warning, no lock, no save), and what tells a live seat (its pane and the Codex registry) is only read.
func (a *App) SharedSeatsAt(path, thread string) []string {
	c, err := crew.Load(path)
	if err != nil {
		return nil
	}

	st, err := shift.Read(c.StateDir())
	if err != nil {
		return nil
	}

	st.FoldWas(c.Was())

	s := &shift.Shift{
		Crew:  c,
		State: st,
		Tmux:  &roleproc.LazyTmux{Socket: c.Socket(), Drop: c.DropEnv, Owner: tmux.OwnerTag(c.Path)},
		Reg:   &registry.Registry{Namespace: c.Namespace},
		Now:   time.Now,
	}

	if a.ShiftSeams != nil {
		a.ShiftSeams(s)
	}

	return s.SharedSeatsOfSession(thread)
}

// SamePath reports whether two paths name one file, as absolute paths.
func SamePath(x, y string) bool {
	ax, err1 := filepath.Abs(x)
	ay, err2 := filepath.Abs(y)

	return err1 == nil && err2 == nil && filepath.Clean(ax) == filepath.Clean(ay)
}

// CrewKeyAt is the key of the crew whose file is at path, as this node's crews are named (default, or its ~/.zmina/<name>/);
// for a file no crew of this node has, its directory's name.
func CrewKeyAt(path string) string {
	for _, c := range localnode.LocalCrews("") {
		if SamePath(c.Path, path) {
			return c.Key
		}
	}

	return filepath.Base(filepath.Dir(path))
}

// By is who runs this command: $ZMINA_ROLE, else the owner's hand.
func By() string {
	if r := os.Getenv("ZMINA_ROLE"); r != "" {
		return r
	}

	return "hand"
}
