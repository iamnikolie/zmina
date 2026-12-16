package crewline

import (
	"fmt"
	"io"

	"github.com/iamnikolie/zmina/internal/shift"
)

// ReportLine records a keyed report from the calling role and says whether it was queued: identical repeats count instead of
// notifying again.
func ReportLine(out io.Writer, s *shift.Shift, key, text string) error {
	q, err := s.Report(s.By, key, text)
	if err != nil {
		return err
	}
	if q {
		// A new report goes to the dispatcher now when it can take one, else with the beat.
		s.Deliver()
	}
	fmt.Fprintf(out, "report %s · queued: %t\n", key, q)
	return nil
}
