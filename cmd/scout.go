package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/watch"
)

// scoutTitleMax bounds the title a scout's task gets from its news.
const scoutTitleMax = 80

// scoutTask makes the task of a scout's news the way task new makes one: the routes pick the seat (or the task: block's role,
// with the routes asked all the same), the task carries the scout's memory as the file says it now, and it is handed to the seat
// at once when it is up, or the seat is started on it with reconcile: assign. No dispatcher is asked.
func (a *app) scoutTask(s *shift.Shift, w *crew.Watch, e watch.Event) (task.Task, error) {
	wt := w.Task

	text, cut, err := shift.ReadScoutMemory(wt.MemoryPath())
	if err != nil {
		return task.Task{}, fmt.Errorf("the scout's memory %s does not read: %w", wt.MemoryPath(), err)
	}

	// The news of a run with several events comes folded under the watch's name: "<watch> — a <url a>, b <url b>". It is said
	// once. Each event's text carries its own url (shift.FinishWatch); the first is the task's --url.
	news := strings.TrimPrefix(watch.OneLine(e.Text), w.Name+" — ")

	asked := wt.Asked + "\n\n" + w.Name + ": " + news

	args, byRoute := []string{asked}, wt.Role == ""
	if !byRoute {
		role, through := throughLead(s, wt.Role, asked)
		args = []string{role, through}
	}

	pick, err := a.PickRole(s, cli.RouteAsk{Repo: wt.Repo, Project: wt.Project, Kind: wt.Kind}, byRoute, "", args)
	if err != nil {
		return task.Task{}, err
	}

	title := wt.Title
	if title == "" {
		title = txt.Clip(w.Name+": "+withoutURLs(strings.TrimPrefix(watch.OneLine(e.Text), w.Name+" — ")), scoutTitleMax)
	}

	n := ledger.NewTask{
		Title: title, Project: wt.Project, URL: e.URL, Repo: wt.Repo, Worktree: wt.Worktree, Criteria: wt.Criteria,
		Note: "made by scout " + w.Name, Class: task.Class(wt.Class),
		Scout: &task.Scout{Watch: w.Name, Memory: wt.MemoryPath(), Text: text, Cut: cut},
	}

	// A scout's task is background work unless its task: block says otherwise: while its class waits for the plan's pace it is
	// made waiting (task.Paced), not handed; the ticker hands it once its class goes again.
	n.Paced = a.pacedFor(s, pick.Role, task.Task{Class: n.Class, Scout: n.Scout}.ClassOf())

	t, pane, err := a.OpenTask(s, pick, n)
	if err != nil || t.WaitsForPace() {
		return t, err
	}

	if pane.State == tmux.Up {
		return a.handOut(s, t)
	}

	// A seat that is down is started on it with reconcile: assign; else the task waits for it, as any task does.
	if started, _ := a.assignTo(s, t, pane); started {
		if again, gerr := s.Tasks.Get(t.ID); gerr == nil {
			t = again
		}
	}

	return t, nil
}

// withoutURLs is a line without its links: a title says what, the asked text says where.
func withoutURLs(s string) string {
	words := strings.Fields(s)
	out := words[:0]

	for _, w := range words {
		if strings.HasPrefix(w, "https://") || strings.HasPrefix(w, "http://") {
			if n := len(out); n > 0 && strings.HasSuffix(w, ",") {
				out[n-1] += ","
			}

			continue
		}

		out = append(out, w)
	}

	return strings.Join(out, " ")
}

func (a *app) watchResumeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <watch>",
		Short: "Run a paused scout again: the tasks it made that were closed with nothing so far no longer count",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				line, err := s.ResumeScout(args[0])
				if err != nil {
					return err
				}

				fmt.Fprintln(a.Out, line)

				return nil
			})
		},
	}
}

// scoutLine is what watch ls says of a scout under its table.
func scoutLine(name string, v *shift.ScoutView) string {
	seat := "the routes pick"
	if v.Seat != "" {
		seat = v.Seat
	}

	var parts []string

	switch {
	case v.Paused:
		parts = append(parts, shift.PauseWhy(name, v.Empty[:v.PauseAfter]))
	case v.Open != "":
		parts = append(parts, v.Open+" open: no new task until it closes")
	}

	if !v.Paused && len(v.Empty) > 0 && v.PauseAfter > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d empty closes", len(v.Empty), v.PauseAfter))
	}

	out := fmt.Sprintf("%s is a scout: %s; memory %s", name, seat, v.Memory)
	if len(parts) > 0 {
		out += "; " + strings.Join(parts, "; ")
	}

	return out
}
