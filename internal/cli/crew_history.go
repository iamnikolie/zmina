package cli

import (
	"fmt"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
)

// WarnCrewHistory says on stderr that a change was made but its version could not be kept.
func (a *App) WarnCrewHistory(s crew.Saved) {
	if s.HistoryErr != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", s.HistoryErr)
	}

	if s.SourceErr != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", s.SourceErr)
	}
}

// NoticeCrewFile keeps the crew file in its history when it is not what was last recorded: an edit made outside
// zmina is told in a crew-changed event on the first command that loads the file. When nothing changed it reads two
// small files and writes nothing, so every command and the ticker's every beat may call it.
func NoticeCrewFile(path string, raw []byte) error {
	r, err := crew.HistoryOf(path).Notice(raw)
	if err != nil {
		return err
	}

	crew.LogVersions(&events.Log{Path: crew.Layout{Dir: filepath.Dir(path)}.Events()}, []crew.Recorded{r})

	return nil
}
