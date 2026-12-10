package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// What the beat did starts with what the plans' thresholds did, and it is a slice of its own: a line later added to the beat's did must
// not be written into the spare room of the limits' slice, nor a line added to that one into the beat's.
func TestTickAlarmsKeepsDidApartFromLimited(t *testing.T) {
	s := &Shift{}
	b := &tickBeat{now: time.Now(), limited: make([]string, 1, 8)}
	b.limited[0] = "limits: dev held"

	s.tickAlarms(b)

	assert.Equal(t, []string{"limits: dev held"}, b.did, "the limits' lines come first, then what the alarms and the sweeps did")
	assert.NotSame(t, &b.limited[0], &b.did[0], "did is not the limits' backing array")

	b.did = append(b.did, "dev: started")
	_ = append(b.limited, "limits: ops held")
	assert.Equal(t, []string{"limits: dev held", "dev: started"}, b.did)
}
