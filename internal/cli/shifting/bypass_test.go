package shifting

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/shift"
)

func TestOldModeLines(t *testing.T) {
	assert.Empty(t, oldModeLines([]shift.View{{Role: "dev"}}))
	assert.Equal(t, []string{"bypass was switched; still in the old mode until their turn ends: dev, qa (zmina bypass)"},
		oldModeLines([]shift.View{{Role: "dev", OldMode: true}, {Role: "lead"}, {Role: "qa", OldMode: true}}))
}
