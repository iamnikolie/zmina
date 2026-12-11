package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/duty"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/shift"
)

// loginEvery is how often the ticker asks claude whether the crew's login still holds. The answer is a call to the claude binary,
// so it is asked a few times a day, not every beat. While the last answer put an item on the owner's todo it is asked every
// loginRecheck, so that the item closes soon after the owner logs in.
const (
	loginEvery   = 6 * time.Hour
	loginRecheck = 15 * time.Minute
)

// claimTTL is how long a crew keeps a duty its machine's crews share without asking again: its beats ask each minute, so a
// crew that stopped hands the duty on after this.
const claimTTL = 10 * time.Minute

// holdDuty says whether crew c holds the duty called what among the crews of this machine (internal/duty), and renews its hold when it
// does. The crew is told apart by its state directory, which no two share.
func holdDuty(c *crew.Crew, what string, now time.Time) (bool, error) {
	return duty.Hold(crew.ExpandHome("~/.zmina"), what, c.StateDir(), now, claimTTL)
}

// loginKey is the condition of the owner's todo item about the Claude login of a namespace.
const loginKey = "login/"

// loginRead asks claude about the login of a namespace (doctor.ReadLogin); tests replace it.
var loginRead = doctor.ReadLogin

// loginStamp is login.json next to the crew file: when claude was last asked, and whether its answer was that the login is gone or
// runs out (an item waits on the owner's todo).
type loginStamp struct {
	Asked time.Time `json:"asked"`
	Bad   bool      `json:"bad,omitempty"`
}

func loginStampPath(dir string) string { return filepath.Join(dir, "login.json") }

// loginBeat puts the crew's Claude login on the owner's todo while it is gone or runs out within doctor.LoginWarn, with the
// command that logs in again, and closes the item once it holds again. Not the dispatcher's: it cannot log in for the owner. It asks
// claude at most once in loginEvery (the stamp is written before the call, so a beat that cannot record it asks nothing), and a
// claude that could not tell leaves the todo as it is: only a definite answer opens or closes the item.
func (a *app) loginBeat(now time.Time) {
	c, err := crew.Load(a.crewPath())
	if err != nil || !hasClaudeRole(c) {
		return
	}

	dir := c.StateDir()

	var seen loginStamp
	if raw, err := os.ReadFile(loginStampPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &seen)
	}

	every := loginEvery
	if seen.Bad {
		every = loginRecheck
	}

	if !seen.Asked.IsZero() && !now.Before(seen.Asked) && now.Sub(seen.Asked) < every {
		// An item of this crew's waits on the login, and the machine's other crews running under it must still find it held.
		if seen.Bad {
			_, _ = holdDuty(c, loginKey+c.Namespace, now)
		}

		return
	}

	if !a.writeLoginStamp(dir, loginStamp{Asked: now, Bad: seen.Bad}) {
		return
	}

	// The claude roles start: the same binary, found the way a role finds it.
	bin, err := lookIn(shift.RolePath(os.Getenv("PATH")), c.Claude)
	if err != nil {
		return
	}

	st, err := loginRead(bin, c.Namespace)
	if err != nil {
		return
	}

	cond, bad := loginCondition(c.Namespace, st, now)
	cond.Claim = loginKey + c.Namespace

	var told string

	_ = a.withState(func(s *shift.Shift) error {
		key := loginKey + c.Namespace
		if bad {
			if made, _ := s.Raise(cond); made {
				told = cond.Title
			}
		}

		s.Settle(loginKey, func(k string) bool { return bad && k == key }, "the login holds again")

		return nil
	})

	a.writeLoginStamp(dir, loginStamp{Asked: now, Bad: bad})

	if told != "" {
		a.printTick([]string{told + ": on the owner's todo"})
	}
}

// writeLoginStamp records when claude was asked; it says whether it was written.
func (a *app) writeLoginStamp(dir string, st loginStamp) bool {
	raw, err := json.Marshal(st)

	return err == nil && fsx.WriteFile(loginStampPath(dir), append(raw, '\n'), 0o600) == nil
}

// loginCondition is the todo item for a login that is gone or runs out soon; bad is false when it holds.
func loginCondition(namespace string, st doctor.Login, now time.Time) (cond shift.Condition, bad bool) {
	where := crew.Tilde(namespace)
	cond = shift.Condition{Key: loginKey + namespace,
		Fix: "CLAUDE_CONFIG_DIR=" + crew.CmdPath(namespace) + " claude  (then type /login)"}

	switch {
	case !st.LoggedIn:
		cond.Title = "Claude is not logged in under " + where
		cond.Text = "Claude has no login under " + where + ", so a role of this crew starts on the login screen and reads nothing."

		return cond, true
	case !st.LoginExpiresAt.IsZero() && st.LoginExpiresAt.Sub(now) < doctor.LoginWarn:
		day := st.LoginExpiresAt.Local().Format("Mon 2 Jan 15:04")
		cond.Title = "The Claude login under " + where + " expires " + day
		cond.Text = fmt.Sprintf("The Claude login under %s expires on %s. After that the roles of this crew start on the login screen.",
			where, day)

		return cond, true
	}

	return cond, false
}
