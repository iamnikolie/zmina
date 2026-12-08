package cmd

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The doctor's review line says one review in how many is planted.
func TestDoctorSaysPlantIsOn(t *testing.T) {
	file := testCrew(t, reviewSeats+"  alex: {}\n"+verifyRoutes+"auto_review: {verify: on, plant: 10}\n")

	var got []string

	checkReview(mustCrew(t, file), func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	})

	assert.Contains(t, got, "review ok auto_review: 2 rounds · first reviewer, again dev2, dev, alex · verify on (a reject's findings are "+
		"checked by another seat of the rule before the author gets them) · plant 1 in 10 (a round-1 review reads a copy with a known "+
		"defect; the catches are scored in zmina usage)")
}
