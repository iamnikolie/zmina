package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
)

// PluginLast is how a plugin's newest run ended, for ls.
type PluginLast struct {
	At    time.Time `json:"at"`
	Event string    `json:"event"`
	ID    string    `json:"id"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
}

// PluginRow is one plugin in ls.
type PluginRow struct {
	Name string `json:"name"`
	// Program is where its program is, empty when it is not found (Problem says why, and where it is looked for).
	Program         string      `json:"program"`
	Found           bool        `json:"found"`
	Via             string      `json:"via,omitempty"`
	Problem         string      `json:"problem,omitempty"`
	Events          []string    `json:"events"`
	QuietWhenActive string      `json:"quiet_when_active"`
	Timeout         string      `json:"timeout"`
	DialogAfter     string      `json:"dialog_after"`
	Last            *PluginLast `json:"last,omitempty"`
	// Open is what it was told of that is still open, Waiting the events waiting for another try. Partial is what the last
	// look could not read, empty when it read all.
	Open    int    `json:"open"`
	Waiting int    `json:"waiting"`
	Partial string `json:"partial,omitempty"`
}

// PluginRows reads every plugin of the crew: where its program is, and what its told file says of its last run.
func PluginRows(c *crew.Crew) ([]PluginRow, []string) {
	var (
		rows  []PluginRow
		warns []string
	)

	for _, pl := range c.Plugins {
		row := PluginRow{Name: pl.Name, Events: pl.Events(), QuietWhenActive: SpanOff(pl.QuietD()), Timeout: pl.TimeoutD().String(),
			DialogAfter: pl.DialogAfterD().String()}

		if prog, err := plugin.Resolve(pl, c.Layout().Dir); err != nil {
			row.Problem = err.Error()
		} else {
			row.Program, row.Found, row.Via = prog.Path, true, prog.Via
		}

		st, err := plugin.Load(c.Layout().PluginTold(pl.Name))
		if err != nil {
			warns = append(warns, err.Error())
		}

		// What the told file says is data once it is read: quoted as any quotation, however it came to say it.
		if l := st.Last; l != nil {
			row.Last = &PluginLast{At: l.At, Event: shift.QuoteN(l.Event, 40), ID: shift.QuoteN(l.ID, 80), OK: l.OK, Error: shift.QuoteN(l.Err, 200)}
		}

		row.Open, row.Waiting, row.Partial = st.Open(), len(st.Queue), shift.QuoteN(st.Partial, 200)
		rows = append(rows, row)
	}

	return rows, warns
}

func SpanOff(d time.Duration) string {
	if d <= 0 {
		return "off"
	}

	return d.String()
}

// NotifyWait is how long the crew's notify command may take for one reminder.
const NotifyWait = 30 * time.Second

// Notify runs the crew's Notify command for one event (crew.NotifyReminder, NotifyBlocking, NotifyAsk, in
// $ZMINA_EVENT): the text is its last argument (for a shell string, $1) and $ZMINA_REMIND; $ZMINA_ALARM is the id of
// what it is about (the alarm's, the todo items' separated by spaces).
func Notify(c *crew.Crew, event, id, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), NotifyWait)
	defer cancel()

	line := c.Notify.ExecLine()
	if c.Notify.Argv != nil {
		line = append(append([]string{}, line...), text)
	} else {
		line = append(line, "zmina", text)
	}

	cmd := exec.CommandContext(ctx, line[0], line[1:]...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), "ZMINA_REMIND="+text, "ZMINA_ALARM="+id, "ZMINA_EVENT="+event,
		"ZMINA_CREW="+c.Path)

	out, err := cmd.CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			line, _, _ := strings.Cut(msg, "\n")

			return fmt.Errorf("%w: %s", err, line)
		}

		return err
	}

	return nil
}

func Outcome(r plugin.Result, timeout time.Duration) string {
	if r.OK() {
		return "taken"
	}

	return "failed (" + r.Reason(timeout) + ")"
}

func Indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }
