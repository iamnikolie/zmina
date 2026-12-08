package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ask_budget is how many questions a role may put to the owner in 7 days: off by default, the crew's for every role but the
// dispatcher, a role's own over it (off too).
func TestAskBudget(t *testing.T) {
	dir := t.TempDir()
	load := func(body, roles string) (*Crew, error) {
		return Load(write(t, "dir: "+dir+"\n"+body+"roles:\n  dispatcher:\n"+roles))
	}

	limit := func(c *Crew, name string) int {
		r, err := c.Role(name)
		require.NoError(t, err)

		return r.AskBudgetLimit()
	}

	c, err := load("", "  dev:\n")
	require.NoError(t, err)
	assert.Zero(t, limit(c, "dev"), "off when the crew file says nothing")
	assert.Zero(t, limit(c, "dispatcher"))

	c, err = load("ask_budget: 5\n", "  dev:\n  planner:\n    ask_budget: 12\n  devops:\n    ask_budget: \"off\"\n")
	require.NoError(t, err)
	assert.Equal(t, 5, limit(c, "dev"))
	assert.Equal(t, 12, limit(c, "planner"))
	assert.Zero(t, limit(c, "devops"), "a role's off over the crew's number")
	assert.Zero(t, limit(c, "dispatcher"), "the crew's number never limits the dispatcher")

	c, err = Load(write(t, "dir: "+dir+"\nask_budget: 5\nroles:\n  dispatcher:\n    ask_budget: 20\n"))
	require.NoError(t, err)
	assert.Equal(t, 20, limit(c, "dispatcher"), "its own number does")

	for body, want := range map[string]string{
		"ask_budget: -1\n":   `ask_budget "-1": a number of questions`,
		"ask_budget: many\n": `ask_budget "many"`,
	} {
		_, err := load(body, "")
		require.Error(t, err, body)
		assert.Contains(t, err.Error(), want)
	}

	_, err = load("", "  dev:\n    ask_budget: 2.5\n")
	require.ErrorContains(t, err, `role dev: ask_budget "2.5"`)
}
