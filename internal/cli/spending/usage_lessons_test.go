package spending

import (
	"bytes"
	"testing"

	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/stretchr/testify/assert"
)

func TestUsageSaysLearnApartFromLessons(t *testing.T) {
	var out bytes.Buffer

	printLessons(&out, []usage.Lesson{{Crew: "default", Cost: 2}, {Crew: "default", Cost: 1.5, Kind: "learn"}})
	assert.Contains(t, out.String(), "Lessons triage $2.00: default $2.00 (once).")
	assert.Contains(t, out.String(), "zmina learn $1.50: default $1.50 (once).")
}
