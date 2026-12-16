package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/screenrules"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Reading a role's screen: the reader and the crew's own screen rules.

// ScreenRulesTold is the refusals already told in this process, by file and reason.
var ScreenRulesTold sync.Map

// screenRulesEvery is how often one reason is put in the event log: the ticker is a new process every beat, and a file that stays
// wrong would be an event a minute.
const screenRulesEvery = 24 * time.Hour

// ScreenRulesEvent is the event a refused screen-rules.yaml leaves in the log.
const ScreenRulesEvent = "screen-rules-refused"

// PrintableLine is a text as one line of printable characters: control, format and bidirectional characters gone and white
// space folded. A reason that came out of a file or a path is printed to a terminal, where such a character is a command.
func PrintableLine(s string) string { return strings.Join(strings.Fields(tmux.Printable(s)), " ") }

// RefusalReason is why a screen-rules.yaml was refused, as one printable line, cut.
func RefusalReason(err error) string { return txt.Clip(PrintableLine(err.Error()), 300) }

// TellRefusedScreenRules says that the crew's screen-rules.yaml was refused and the embedded rules stay in force, outside doctor:
// once in this process on the command's error stream, as the crew file's warnings are (not for a command a hook runs), and as an
// event in the log, once a day for each distinct reason, by a small marker beside the crew's other files (ScreenRulesTold): the
// log is never read for it. Nothing here fails a command.
func (a *App) TellRefusedScreenRules(c *crew.Crew, o screenrules.Overrides) {
	if o.Err == nil {
		return
	}

	reason, path := RefusalReason(o.Err), PrintableLine(o.Path)

	if _, told := ScreenRulesTold.LoadOrStore(path+"\x00"+reason, true); told {
		return
	}

	if !a.Hook {
		fmt.Fprintf(a.Err, "zmina: warning: %s is ignored and the embedded screen rules stay in force: %s (zmina doctor)\n", path, reason)
	}

	now := time.Now()
	if !screenRulesDue(c.Layout().ScreenRulesTold(), screenRulesKey(path, reason), now) {
		return
	}

	_ = EventLog(c).Add(events.Event{TS: now, Event: ScreenRulesEvent, By: a.ActorOver(c), Detail: reason})
}

// screenRulesKey names a refusal in the marker: a hash of the file and the reason, so that the marker keeps no words of it.
func screenRulesKey(path, reason string) string {
	sum := sha256.Sum256([]byte(path + "\x00" + reason))

	return hex.EncodeToString(sum[:8])
}

// screenRulesMarkerMax bounds the marker: the reasons told within a day, the newest of them.
const screenRulesMarkerMax = 16

// screenRulesDue reports whether a refusal was not put in the log within screenRulesEvery, and notes in the marker that it is
// now. A marker that does not read, or a time in it that is yet to come, says it is due; a directory that cannot keep one tells
// every time, which is no worse than a refusal that was never kept.
func screenRulesDue(marker, key string, now time.Time) bool {
	told := map[string]time.Time{}

	if f, err := os.Open(marker); err == nil {
		raw, _ := io.ReadAll(io.LimitReader(f, 1<<16))
		_ = f.Close()

		if json.Unmarshal(raw, &told) != nil {
			told = map[string]time.Time{}
		}
	}

	if at, ok := told[key]; ok && !at.After(now) && now.Sub(at) < screenRulesEvery {
		return false
	}

	told[key] = now

	for k, at := range told {
		if now.Sub(at) >= screenRulesEvery || at.After(now) {
			delete(told, k)
		}
	}

	for len(told) > screenRulesMarkerMax {
		oldest := ""

		for k, at := range told {
			if oldest == "" || at.Before(told[oldest]) {
				oldest = k
			}
		}

		delete(told, oldest)
	}

	told[key] = now

	if raw, err := json.Marshal(told); err == nil {
		_ = fsx.WriteFile(marker, append(raw, '\n'), 0o600)
	}

	return true
}
