package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// exitDown is send dispatcher --if-up's exit code when the dispatcher is not up.
const exitDown = 3

// dispatcherWord is the word zmina send takes for this crew's dispatcher, whatever its key.
const dispatcherWord = "dispatcher"

// dispatcherLine is what zmina send dispatcher was given beside its text.
type dispatcherLine struct {
	whenIdle, ifUp, signal bool
	from, key              string
	task                   string
}

// sendDispatcher is zmina send dispatcher (note and report, its old names): with --key a keyed report, with --when-idle,
// no --task and --signal, --if-up or --from a signal as note queued it (its queue, its dedupe); it says it handled the line.
// Any other line, a plain --when-idle among them, is send's own to the dispatcher's key (to): one line with an S-id, said
// again until it is acked. A role of this crew called dispatcher that is not its dispatcher keeps its name for such a
// line; a signal and a report are only ever the dispatcher's, so they go to it, as note and report always sent them.
func (a *app) sendDispatcher(words []string, o dispatcherLine) (to string, handled bool, err error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return "", false, err
	}

	signal := o.signal || o.ifUp || o.from != ""

	switch {
	case cr.Dispatcher != dispatcherWord && cr.Roles[dispatcherWord] != nil && !signal && o.key == "":
		return dispatcherWord, false, nil
	case o.key != "" && (signal || o.task != ""):
		return "", false, errors.New("--key is a report from the calling role: it takes neither --signal, --if-up, --from nor --task")
	case o.key == "" && signal && (!o.whenIdle || o.task != ""):
		return "", false, errors.New("--signal, --if-up and --from shape a signal for the dispatcher: they go with --when-idle and without --task")
	case o.key == "" && !signal:
		return cr.Dispatcher, false, nil
	}

	text := strings.Join(words, " ")

	return cr.Dispatcher, true, a.WithState(func(s *shift.Shift) error {
		if o.key != "" {
			return a.reportLine(s, o.key, text)
		}

		return a.noteLine(s, o.from, text, o.ifUp)
	})
}

// noteLine queues a signal for the dispatcher as note queued it and says what became of it: delivered, queued, or already
// queued; with ifUp nothing while the dispatcher is not up (exit 3).
func (a *app) noteLine(s *shift.Shift, from, text string, ifUp bool) error {
	if from == "" {
		from = s.By
	}

	queued, err := s.Note(from, text, ifUp)
	if errors.Is(err, shift.ErrNotUp) {
		return &cli.ExitError{Code: exitDown, Msg: "the dispatcher is not up; nothing queued"}
	}

	if err != nil {
		return err
	}

	if !queued {
		fmt.Fprintln(a.Out, "already queued for the dispatcher")

		return nil
	}

	// It goes now when the dispatcher can take it (between turns, or into its turn), not at the next beat.
	if line := s.Deliver(); line != "" {
		fmt.Fprintln(a.Out, "delivered to the dispatcher")

		return nil
	}

	fmt.Fprintln(a.Out, "queued for the dispatcher: it goes once it can take it")

	return nil
}
