package shifting

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/shift"
)

// A long conversation nothing of zmina's will shorten is said in the role's status, not on the owner's todo.
func TestContextCellSaysALongConversation(t *testing.T) {
	assert.Equal(t, "219k", contextCell(shift.View{Context: 219_000}))
	assert.Equal(t, "219k long", contextCell(shift.View{Context: 219_000, Long: true}))
	assert.Equal(t, "419k/400k long", contextCell(shift.View{Context: 419_000, ContextMax: 400_000, Long: true}))
}
