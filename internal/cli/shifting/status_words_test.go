package shifting

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
)

// ls says what kind of error ended the turn, when it is not a transient one, and until when the queue waits for it.
func TestStatusWordsSayTheKindAndTheHold(t *testing.T) {
	at := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

	for name, tc := range map[string]struct {
		view shift.View
		want string
	}{
		"transient": {shift.View{Status: "idle", TurnError: "server_error: Overloaded"},
			"idle (last turn ended in an API error: server_error: Overloaded)"},
		"account": {shift.View{Status: "idle", TurnError: "billing_error", TurnErrorKind: "account", TurnErrorHeldUntil: at.Add(shift.AccountHold)},
			"idle (last turn ended in an API error, account problem, needs the owner, queue held until 12:30 UTC: billing_error)"},
		"a limit": {shift.View{Status: "idle", TurnError: "rate_limit", TurnErrorKind: "limit", TurnErrorReset: at.Add(3 * time.Hour),
			TurnErrorHeldUntil: at.Add(3 * time.Hour)},
			"idle (last turn ended in an API error, usage limit, resets Sat 15:00 UTC, queue held until 15:00 UTC: rate_limit)"},
		"a limit, the hold over": {shift.View{Status: "idle", TurnError: "rate_limit", TurnErrorKind: "limit"},
			"idle (last turn ended in an API error, usage limit: rate_limit)"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, statusWords(tc.view))
		})
	}
}
