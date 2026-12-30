// Package pluginhost reads local plugin state and dispatches crew notifications.
package pluginhost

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
	"github.com/iamnikolie/zmina/internal/task"
)

// Last is how a plugin's newest run ended, for ls.
type Last struct {
	At    time.Time `json:"at"`
	Event string    `json:"event"`
	ID    string    `json:"id"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
}

// Row is one plugin in ls.
type Row struct {
	Name string `json:"name"`
	// Program is where its program is, empty when it is not found (Problem says why, and where it is looked for).
	Program         string   `json:"program"`
	Found           bool     `json:"found"`
	Via             string   `json:"via,omitempty"`
	Problem         string   `json:"problem,omitempty"`
	Events          []string `json:"events"`
	QuietWhenActive string   `json:"quiet_when_active"`
	Timeout         string   `json:"timeout"`
	DialogAfter     string   `json:"dialog_after"`
	Last            *Last    `json:"last,omitempty"`
	// Open is what it was told of that is still open, Waiting the events waiting for another try. Partial is what the last
	// look could not read, empty when it read all.
	Open    int    `json:"open"`
	Waiting int    `json:"waiting"`
	Partial string `json:"partial,omitempty"`
	// Source is how its source stands; nil for a plugin that is none.
	Source *SourceRow `json:"source,omitempty"`
}

// SourceRow is how a plugin's source stands: its last pull, its tasks that are active, the reports that failed and wait.
type SourceRow struct {
	// On is the events of its own tasks it is told of besides the crew's (source.on).
	On   []string        `json:"on,omitempty"`
	Pull *plugin.PullRun `json:"pull,omitempty"`
	Open int             `json:"open"`
	// Asked is how many items wait for the owner's yes.
	Asked   int `json:"asked,omitempty"`
	Waiting int `json:"waiting"`
}

func sourceRow(c *crew.Crew, name string) (*SourceRow, error) {
	st, err := plugin.LoadSource(c.Layout().PluginSource(name))
	if err != nil {
		return &SourceRow{}, err
	}

	row := &SourceRow{Pull: st.Last, Waiting: st.Failing()}
	if p := row.Pull; p != nil {
		p.Err = shift.QuoteN(p.Err, 200)
	}

	store := &task.Store{Dir: c.Layout().Tasks()}

	for _, e := range st.Items {
		if e.Task == "" {
			if e.Ask != "" {
				row.Asked++
			}

			continue
		}

		if t, err := store.Get(e.Task); err == nil && t.State.Active() {
			row.Open++
		}
	}

	return row, nil
}

// Rows reads every plugin of the crew: where its program is, and what its told file says of its last run.
func Rows(c *crew.Crew) ([]Row, []string) {
	var (
		rows  []Row
		warns []string
	)

	for _, pl := range c.Plugins {
		row := Row{Name: pl.Name, Events: pl.Events(), QuietWhenActive: spanOff(pl.QuietD()), Timeout: pl.TimeoutD().String(),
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
			row.Last = &Last{At: l.At, Event: shift.QuoteN(l.Event, 40), ID: shift.QuoteN(l.ID, 80), OK: l.OK, Error: shift.QuoteN(l.Err, 200)}
		}

		row.Open, row.Waiting, row.Partial = st.Open(), len(st.Queue), shift.QuoteN(st.Partial, 200)
		if pl.Source != nil {
			if row.Source, err = sourceRow(c, pl.Name); err != nil {
				warns = append(warns, err.Error())
			}

			row.Source.On = pl.Source.On
		}

		rows = append(rows, row)
	}

	return rows, warns
}

func spanOff(d time.Duration) string {
	if d <= 0 {
		return "off"
	}

	return d.String()
}

// notifyWait is how long the crew's notify command may take for one reminder.
const notifyWait = 30 * time.Second

// Notify runs the crew's Notify command for one event (crew.NotifyReminder, NotifyBlocking, NotifyAsk, in
// $ZMINA_EVENT): the text is its last argument (for a shell string, $1) and $ZMINA_REMIND; $ZMINA_ALARM is the id of
// what it is about (the alarm's, the todo items' separated by spaces).
func Notify(c *crew.Crew, event, id, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), notifyWait)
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
