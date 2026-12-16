package cli

import "github.com/iamnikolie/zmina/internal/shift"

// SourceFooter is what zmina ls says of the crew file against git: nothing while it is committed and level with its remote, else
// why no role starts and each drift, a line each.
func SourceFooter(s *shift.Shift) []string {
	startErr, drift := s.SourceTrouble()

	var out []string
	if startErr != "" {
		out = append(out, "source: no role starts: "+startErr)
	}

	for _, l := range drift {
		out = append(out, "source: "+l)
	}

	return out
}
