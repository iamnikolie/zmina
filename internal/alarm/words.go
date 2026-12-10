package alarm

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/txt"
)

// StateWords is set, off, or rang with what it became; failed, or set and trying again, with how often and why.
func StateWords(al Alarm) string {
	out := string(al.State)

	switch {
	case al.State == Failed:
		out = "failed, not delivered after " + Tries(al.Tries) + txt.IfSet(": ", al.TryErr)
	case al.State == Set && al.Owed != "":
		out = "set, not delivered yet (" + Tries(al.Tries) + txt.IfSet(", last: ", al.TryErr) + ")"
	case al.State == Rang && al.Ask != "":
		out += " → " + al.Ask
	}

	if al.Err != "" {
		out += " (" + al.Err + ")"
	}

	return out
}

// Tries is a count of tries in words.
func Tries(n int) string {
	if n == 1 {
		return "1 try"
	}

	return fmt.Sprintf("%d tries", n)
}
