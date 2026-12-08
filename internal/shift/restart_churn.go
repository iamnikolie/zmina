package shift

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
)

const (
	// churnCount restart_at restarts of a role on one task within churnWindow are a role that restarts again and again: each
	// fresh start fills its context back up to restart_at soon after it starts.
	churnCount  = 5
	churnWindow = 4 * time.Hour
	// churnRead is how much of the end of a role's rotation record the count reads: room for many more rotations than it needs.
	churnRead = 256 << 10
	// churnBy is who files the owner's item about it.
	churnBy = "restart-churn"
)

// churnKey names, in RecordNotified, that the owner was told that role restarts again and again on task: once, ever.
func churnKey(role, task string) string { return "restart-churn/" + role + "/" + task }

// restartChurn tells the owner once, on his todo, of each task of tasks the role has been restarted on for restart_at
// churnCount times or more within churnWindow, this restart included: role, task, how many, over how long, the context
// each restart came at, and the likely cause. It reads the role's rotation record, and only when the role restarted for
// restart_at. It returns a line for the log, empty when there is nothing to tell.
func (s *Shift) restartChurn(name, kind string, tasks []string) string {
	if kind != KindRestartAt || len(tasks) == 0 || !s.rotationsOn(name) {
		return ""
	}

	now := s.Now()

	var (
		rots []Rotation
		said []string
	)

	for _, id := range tasks {
		key := churnKey(name, id)
		if s.State.RecordNotified[key] {
			continue
		}

		if rots == nil {
			rots = foldRotationsOf(name, readRotationLines(s.Crew.Layout().Rotations(name), churnRead))
		}

		var (
			n, sum, sized int
			first         time.Time
		)

		for _, r := range rots {
			if r.Kind != KindRestartAt || r.Started.IsZero() || now.Sub(r.Started) > churnWindow ||
				!slices.ContainsFunc(r.Artifacts, func(a RotationArtifact) bool { return a.Task == id }) {
				continue
			}

			if n == 0 {
				first = r.Started
			}

			n++

			if r.From.Context > 0 {
				sum += r.From.Context
				sized++
			}
		}

		if n < churnCount {
			continue
		}

		text := ChurnText(name, id, n, now.Sub(first), sum/max(sized, 1))
		s.log(name, "restart-churn", id, text)
		s.MarkNoted(key)

		said = append(said, s.tellChurn(name, id, n, text, now))
	}

	return strings.Join(said, "; ")
}

// tellChurn puts text on the owner's todo as a look (his digest), or without a todo tells the dispatcher.
func (s *Shift) tellChurn(name, id string, n int, text string, now time.Time) string {
	if s.Asks == nil {
		s.addNotes([]string{text})

		return fmt.Sprintf("%s: restarted %d times on %s: told the dispatcher", name, n, id)
	}

	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: name + " keeps restarting on " + id, Text: text,
		Role: name, Task: id, By: churnBy}, now)
	if err != nil {
		return fmt.Sprintf("%s: restarted %d times on %s: not on the owner's todo: %s", name, n, id, err)
	}

	return fmt.Sprintf("%s: restarted %d times on %s: told the owner (%s)", name, n, id, ask.ID)
}

// ChurnText is what the owner is told of a role that restarts again and again on a task: n restarts within a time, at about
// size of context each, and what likely causes it.
func ChurnText(role, task string, n int, within time.Duration, size int) string {
	every := within / time.Duration(max(n-1, 1))

	text := fmt.Sprintf("%s has restarted %d times on %s in the last %s (every %s or so)", role, n, task, span(within),
		span(max(every, time.Minute)))
	if size > 0 {
		text += fmt.Sprintf(", each time at about %s of context (its restart_at)", Tokens(size))
	}

	return text + ". Each fresh start fills up again soon, so it does little work between restarts. Likely cause: it starts " +
		"big and reads the same large docs again every time. A smaller start (its brief and boot docs) or a higher restart_at " +
		"for it would help."
}
