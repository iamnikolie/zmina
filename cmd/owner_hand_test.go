package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ownerOnly is each command only the owner's hand runs (ownerHand), with what names it in a refusal. Each is refused before it reads or
// writes anything, so the arguments name nothing that exists.
var ownerOnly = []struct {
	what string
	args []string
}{
	{"zmina crew push", []string{"crew", "push", "beta"}},
	{"zmina crew pull", []string{"crew", "pull", "beta"}},
	{"zmina seat move", []string{"seat", "move", "dev", "beta"}},
	{"zmina lesson revert", []string{"lesson", "revert", "L-1"}},
	{"zmina plugin deliver", []string{"plugin", "deliver"}},
}

// refusedAsOwners says whether err is ownerHand's refusal of what: a role's, or a Codex session's that cannot be told from a seat's. A
// later error of the command's own (no node, no such lesson) is not.
func refusedAsOwners(err error, what string) bool {
	return err != nil && (strings.Contains(err.Error(), what+" is the owner's; ") ||
		strings.Contains(err.Error(), what+" is the owner's, and this Codex session"))
}

// The crew a command reads is the caller's pick, and what these commands guard is the node's: a shared seat of one crew pointing --crew at
// a crew with no shared seat is no owner, its own live thread or a child of it; nor is any Codex session while another crew of the node
// does not read. A role is refused as before; the plain terminal stays the owner's way, and with no shared seat on the node a Codex
// session is the owner's own.
func TestOwnerOnlyCommandsAskEveryCrewOfTheNode(t *testing.T) {
	for _, c := range ownerOnly {
		t.Run(c.what, func(t *testing.T) {
			seatFile := testCrew(t, codexSeats("dev"))
			seats := newCodexSeatCrew(t, seatFile, map[string]string{"dev": "thread-1"})

			// testCrew gives each crew a home of its own: the plain crew's is the node's, and the seat crew is one of its crews.
			plain := testCrew(t, "  web: {}\n")
			link := filepath.Join(os.Getenv("HOME"), ".zmina", "seat")
			require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o700))
			require.NoError(t, os.Symlink(filepath.Dir(seatFile), link))

			args := append([]string{"--crew", plain}, c.args...)

			for thread, why := range map[string]string{
				"thread-1":     "a role (dev of crew seat) does not run it",
				"thread-child": "crew seat has seats on the shared Codex daemon",
			} {
				_, _, err := seats.zm(t, "", thread, args...)
				require.True(t, refusedAsOwners(err, c.what), "%s: %v", thread, err)
				assert.Contains(t, err.Error(), why, thread)
			}

			_, _, err := seats.zm(t, "web", "", args...)
			require.True(t, refusedAsOwners(err, c.what), "a role: %v", err)
			assert.Contains(t, err.Error(), "a role (web) does not run it")

			// The owner, from a plain terminal, passes the guard (what the command then finds is its own business).
			_, _, err = seats.zm(t, "", "", args...)
			assert.False(t, refusedAsOwners(err, c.what), "the plain terminal: %v", err)

			// No shared seat on the node, but a crew that does not read: it may hold one, so a Codex session is still refused.
			require.NoError(t, os.Remove(link))
			require.NoError(t, os.Mkdir(link, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(link, "crew.yaml"), []byte("roles: [\n"), 0o600))

			_, _, err = seats.zm(t, "", "thread-child", args...)
			require.True(t, refusedAsOwners(err, c.what), "a crew that does not read: %v", err)
			assert.Contains(t, err.Error(), "while crew seat does not read")

			// With every crew read and none on the shared daemon, the Codex session is the owner's own.
			require.NoError(t, os.RemoveAll(link))

			_, _, err = seats.zm(t, "", "thread-child", args...)
			assert.False(t, refusedAsOwners(err, c.what), "no shared seat on the node: %v", err)
		})
	}
}

// A Codex session is refused while the state of the crew it works does not read: the state says nothing of its thread then, and it is not
// taken for the owner's hand. The plain terminal is not refused by the guard.
func TestOwnerOnlyCommandsFailClosedOnAnUnreadableState(t *testing.T) {
	for _, c := range ownerOnly {
		t.Run(c.what, func(t *testing.T) {
			file := testCrew(t, "  dev: {}\n")
			require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(file), "state.json"), []byte(`{"version": 999}`), 0o600))

			seats := &codexSeatCrew{file: file, pids: map[string]int{}}

			_, _, err := seats.zm(t, "", "thread-owner", c.args...)
			require.True(t, refusedAsOwners(err, c.what), "%v", err)
			assert.Contains(t, err.Error(), "cannot be told from a seat's while the crew or its state does not read")
			assert.Contains(t, err.Error(), "run it from a plain terminal")

			_, _, err = seats.zm(t, "", "", c.args...)
			assert.False(t, refusedAsOwners(err, c.what), "the plain terminal: %v", err)
		})
	}
}
