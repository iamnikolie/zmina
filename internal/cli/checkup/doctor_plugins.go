package checkup

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/pluginhost"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// pluginStuckMargin is what a delivery may take beyond its events' deadlines (reading the todo and the screens, writing) before
// doctor calls it stuck.
const pluginStuckMargin = 2 * time.Minute

// checkPlugins is doctor's line for each plugin of the crew: where its program is (ok), that it is not found or is refused
// (a program anyone could change is not run), or how its last run failed and when, with the events still waiting for a retry.
func checkPlugins(c *crew.Crew, add func(name, level, format string, args ...any)) {
	rows, warns := pluginhost.Rows(c)

	for _, w := range warns {
		add("plugins", "warn", "%s", w)
	}

	for _, r := range rows {
		when := func(t time.Time) string { return t.In(c.Location()).Format("Mon 2 Jan 15:04") }

		switch {
		case !r.Found:
			add("plugins", "warn", "%s: %s — nothing is told to it", r.Name, r.Problem)
		case r.Last != nil && !r.Last.OK:
			add("plugins", "warn", "%s: last run failed %s (%s %s: %s)%s", r.Name, when(r.Last.At), r.Last.Event, r.Last.ID,
				txt.Clip(cli.OneLine(r.Last.Error), 120), waitingWords(r))
		case r.Via == "PATH":
			// Found on the PATH of whoever asks: the ticker's is the one `zmina ticker install` froze, and may not have it.
			add("plugins", "warn", "%s: %s found on this shell's PATH; the ticker's PATH may differ (zmina ticker install froze "+
				"it): keep it in %s or give run an absolute path%s", r.Name, r.Program, filepath.Join(c.Layout().Plugins(), r.Name), waitingWords(r))
		case r.Last != nil:
			add("plugins", "ok", "%s: %s · last run %s %s %s%s", r.Name, r.Program, r.Last.Event, r.Last.ID, when(r.Last.At), waitingWords(r))
		default:
			add("plugins", "ok", "%s: %s · told of %s · no run yet", r.Name, r.Program, cmp.Or(strings.Join(r.Events, ", "), "nothing"))
		}

		if pl, ok := c.PluginNamed(r.Name); ok && pl.Source != nil {
			checkPluginSource(c, pl, add)
		}

		// A delivery that holds its plugin's lock far longer than a pass can take is stuck: a pass is at most MaxPerBeat events, each
		// within the plugin's deadline.
		if pl, ok := c.PluginNamed(r.Name); ok {
			held, pid, since := plugin.Holder(c.Layout().PluginLock(r.Name))
			limit := time.Duration(plugin.MaxPerBeat)*pl.TimeoutD() + pluginStuckMargin

			if held && !since.IsZero() && time.Since(since) > limit {
				add("plugins", "warn", "%s: a delivery (pid %d) has held its lock since %s, longer than a pass can take (%s): "+
					"it looks stuck; ps -p %d", r.Name, pid, when(since), limit.Round(time.Second), pid)
			}
		}
	}

}

// checkPluginSource is doctor's word on a plugin's source: that its last pull failed, or that its file does not read, which stops it.
func checkPluginSource(c *crew.Crew, pl crew.Plugin, add func(name, level, format string, args ...any)) {
	st, err := plugin.LoadSource(c.Layout().PluginSource(pl.Name))

	switch {
	case err != nil:
		add("plugins", "warn", "%s: no work is asked for: %v (mend or restore the file: it is what keeps an item from being filed twice)", pl.Name, err)
	case st.Last != nil && !st.Last.OK:
		add("plugins", "warn", "%s: last pull failed %s: %s", pl.Name, st.Last.At.In(c.Location()).Format("Mon 2 Jan 15:04"),
			txt.Clip(cli.OneLine(st.Last.Err), 120))
	}

	if err != nil {
		return
	}

	// Never dropped, so it is said for as long as it lasts, with what ends it.
	for _, id := range st.Stuck() {
		e := st.Items[id]
		add("plugins", "warn", "%s: the source does not take the report of %s (%d tries: %s); zmina plugin give-up %s %s drops that one report",
			pl.Name, shift.QuoteN(id, 80), e.Tries, txt.Clip(cli.OneLine(e.Err), 120), pl.Name, txt.QuoteArg(id))
	}
}

func waitingWords(r pluginhost.Row) string {
	out := ""

	if r.Waiting > 0 {
		out = fmt.Sprintf(" · %d waiting for a retry", r.Waiting)
	}

	if r.Partial != "" {
		out += " · last look partial: " + r.Partial + " (not judged until it reads)"
	}

	return out
}
