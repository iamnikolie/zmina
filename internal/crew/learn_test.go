package crew

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestLearnKey(t *testing.T) {
	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Learn.On, "off unless the crew file says so")

	c, err = Load(write(t, "dir: "+dir+"\nlearn: on\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.True(t, c.Learn.On)
	assert.False(t, c.Learn.WeeklyOn(), "learn: on is the counter alone")
	assert.Equal(t, "opus", c.Learn.RunModel())
	assert.InDelta(t, 4.0, c.Learn.RunWeekBudget(), 0.001)
	h, m := c.Learn.RunAt()
	assert.Equal(t, [2]int{7, 0}, [2]int{h, m})

	path := write(t, "dir: "+dir+"\nlearn:\n  weekly: on\n  at: \"06:15\"\n  model: sonnet\n  week_budget: 2.5\n  peers: on\n  repo: src/zmina\n"+
		"roles:\n  dispatcher:\n")
	c, err = Load(path)
	require.NoError(t, err)
	assert.True(t, c.Learn.On, "a block is on")
	assert.True(t, c.Learn.WeeklyOn())
	assert.True(t, bool(c.Learn.Peers))
	assert.Equal(t, "sonnet", c.Learn.RunModel())
	assert.InDelta(t, 2.5, c.Learn.RunWeekBudget(), 0.001)
	assert.Equal(t, filepath.Join(filepath.Dir(path), "src/zmina"), c.Learn.Repo)
	h, m = c.Learn.RunAt()
	assert.Equal(t, [2]int{6, 15}, [2]int{h, m})

	c, err = Load(write(t, "dir: "+dir+"\nlearn:\n  weekly: on\n  enabled: false\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Learn.On, "enabled: false keeps the block, off")
	assert.False(t, c.Learn.WeeklyOn())

	for _, body := range []string{"learn: maybe\n", "learn:\n  at: soon\n", "learn:\n  week_budget: -1\n", "learn:\n  weekly: often\n"} {
		_, err := Load(write(t, "dir: "+dir+"\n"+body+"roles:\n  dispatcher:\n"))
		assert.ErrorContains(t, err, "learn", body)
	}

	for want, l := range map[string]Learn{"\"on\"\n": {On: true}, "weekly: true\n": {On: true, Weekly: true}} {
		raw, err := yaml.Marshal(l)
		require.NoError(t, err)
		assert.Equal(t, want, string(raw))
	}
}
