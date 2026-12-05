package cmd

// Who runs a command, and the owner's hand: the check every owner-only command and key stands on (crew history's by: hand, a kind of
// rules on). The accept rule never merges a change of this file by itself (internal/rule, protected paths).

import (
	"fmt"
	"os"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// by is who runs this command: the role a session runs as ($ZMINA_ROLE), else the owner's hand.
func by() string {
	if r := os.Getenv("ZMINA_ROLE"); r != "" {
		return r
	}

	return "hand"
}

// actAs makes a command a shared Codex seat's tool runs the seat's: such a tool runs in the App Server daemon's process, so
// it has no $ZMINA_ROLE and by() says hand, but it carries its thread ($CODEX_THREAD_ID), and the seat whose live
// conversation that is acts as itself (s.By). It needs the state, so it runs after the state is set, not in newShift. The
// environment wins: a command with $ZMINA_ROLE is that role. A thread that is no seat's live one (a child thread, the owner's
// own Codex) stays the owner's hand in a crew with no seat on the shared daemon, and acts as codex-thread in one that has: there it
// cannot be told from a seat whose record lags, and no seat's tool may pass for the owner's hand.
func (a *app) actAs(s *shift.Shift) {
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

// codexThreadHint says, on a refusal to a command that acts as codex-thread, how the owner acts: from a plain shell, which has no
// Codex thread in its environment. Nothing for any other actor.
func codexThreadHint(s *shift.Shift, err error) error {
	if err == nil || s.By != shift.ActorCodexThread {
		return err
	}

	return fmt.Errorf("%w (this command runs in a Codex session no seat of the crew owns, so it acts as %s and not as the owner: "+
		"what only the owner's hand or the dispatcher may do, run from a plain terminal)", err, shift.ActorCodexThread)
}

// codexThreadWords is the hint of codexThreadHint for a refusal written by hand, empty for any other actor.
func codexThreadWords(who string) string {
	if who != shift.ActorCodexThread {
		return ""
	}

	return " (a Codex session no seat of the crew owns acts as " + who + ", not as the owner: run it from a plain terminal)"
}

// actor is who runs this command as the shift would know, for a check made before the state is read: $ZMINA_ROLE, else the owner's
// hand, and for a Codex session with neither, what actAs makes of its thread (a seat, or codex-thread). The state is only read. It names
// who acts and guards nothing: it falls back to the hand where the state does not read and asks the crew being worked alone, so what only
// the owner runs asks ownerHand.
func (a *app) actor() string {
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return role
	}

	if os.Getenv("CODEX_THREAD_ID") == "" {
		return by()
	}

	who := by()

	if err := a.readState(func(s *shift.Shift) error { who = s.By; return nil }); err != nil {
		return by()
	}

	return who
}

// ownerHand is nil when this command runs by the owner's hand, for what only he may do; it fails closed where actor falls back. A role is
// refused; a Codex session is the owner only when the crew and its state read and actAs makes it the hand (its thread is no seat's, and the
// crew has no seat on the shared daemon), and no other crew of this node could own it either (codexThreadOfNoCrew): the crew a command
// reads is the caller's pick (--crew, $ZMINA_CREW, the default), while what the owner's hand guards here is the node's. A crew or state
// that does not read tells nothing of the thread, so it is refused, and the owner acts from a plain terminal, which carries no thread.
// what names the command for the refusal.
func (a *app) ownerHand(what string) error {
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return fmt.Errorf("%s is the owner's; a role (%s) does not run it", what, role)
	}

	if os.Getenv("CODEX_THREAD_ID") == "" {
		return nil
	}

	who := ""

	if err := a.readState(func(s *shift.Shift) error { who = s.By; return nil }); err != nil {
		return fmt.Errorf("%s is the owner's, and this Codex session cannot be told from a seat's while the crew or its state does not read (%v): "+
			"run it from a plain terminal", what, err)
	}

	return a.ownerHandAs(who, what)
}

// ownerHandIn is ownerHand for a command that holds the shift already (under withState or readState): s.By is what actAs made of this
// process over the crew being worked, so the state is not read again; every other crew of the node is asked as ownerHand asks it. A
// command that set s.By itself (the cockpit's "ui", the ticker) does not come here: this is the check of the process's own word.
func (a *app) ownerHandIn(s *shift.Shift, what string) error {
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return fmt.Errorf("%s is the owner's; a role (%s) does not run it", what, role)
	}

	if os.Getenv("CODEX_THREAD_ID") == "" {
		return nil
	}

	return a.ownerHandAs(s.By, what)
}

// ownerHandAs is the end of ownerHand for a Codex session that actAs made who over the crew being worked: only the hand may be the owner,
// and only when no crew of the node could own its thread.
func (a *app) ownerHandAs(who, what string) error {
	if who != "hand" {
		return fmt.Errorf("%s is the owner's; a role (%s) does not run it%s", what, who, codexThreadWords(who))
	}

	return a.codexThreadOfNoCrew(what, os.Getenv("CODEX_THREAD_ID"))
}

// codexThreadOfNoCrew is nil when no crew of this node could own thread: every crew (uiCrews, the one being worked among them) reads, file
// and state, and none has a seat on the shared Codex daemon. A tool of such a seat carries no $ZMINA_CREW and no $ZMINA_ROLE, so the crew
// it reads says nothing of whose it is: a seat of crew X that points --crew at crew Y, or runs in crew X while the default crew is read,
// would pass a check of that crew alone. A crew with a shared seat is refused whether or not one of its seats runs thread now (a child
// thread, or a seat whose record lags, cannot be told from the owner's own Codex); one that does not read is refused for what it may hold.
// Each crew is only read (crew.Load, shift.Read), as sharedSeatsAt does.
func (a *app) codexThreadOfNoCrew(what, thread string) error {
	for _, uc := range uiCrews(a.crewPath()) {
		// A crew file given by --crew outside ~/.zmina is named by its directory, as crewKeyAt names it, not by its file's name.
		uc.Key = crewKeyAt(uc.Path)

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

		if seats := a.sharedSeatsAt(uc.Path, thread); len(seats) > 0 {
			return fmt.Errorf("%s is the owner's; a role (%s of crew %s) does not run it", what, strings.Join(seats, " or "), uc.Key)
		}

		return fmt.Errorf("%s is the owner's; crew %s has seats on the shared Codex daemon, and a Codex session no seat owns cannot be told "+
			"from one of theirs: run it from a plain terminal", what, uc.Key)
	}

	return nil
}
