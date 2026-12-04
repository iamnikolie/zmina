package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLeadKey(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  research-lead:\n  researcher:\n"+
		"    lead: research-lead\n    instances: 3\n  dev:\n"))
	require.NoError(t, err)
	assert.Equal(t, "research-lead", c.Roles["researcher"].Lead)
	assert.Equal(t, "research-lead", c.Roles["researcher"].Instance(2).Lead, "a copy works under its role's lead")
	assert.Empty(t, c.Roles["research-lead"].Lead)
	assert.Empty(t, c.Roles["dev"].Lead, "an ordinary role by default")

	for _, w := range c.Warnings {
		assert.NotContains(t, w, "lead", "a known key")
	}

	for body, want := range map[string]string{
		"  researcher:\n    lead: nobody\n":                                                   `lead "nobody" is not one of the roles`,
		"  researcher:\n    lead: researcher\n":                                               "lead is the role itself",
		"  researcher:\n    lead: dispatcher\n":                                               "lead dispatcher is the dispatcher",
		"  boss:\n  research-lead:\n    lead: boss\n  researcher:\n    lead: research-lead\n": "one level of leads only",
		"  researcher:\n    lead: researcher#2\n    instances: 2\n":                           `lead "researcher#2" is not one of the roles`,
	} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n"+body))
		assert.ErrorContains(t, err, want, body)
	}

	_, err = Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n    lead: dev\n  dev:\n"))
	assert.ErrorContains(t, err, "the dispatcher works under no lead")

	assert.Contains(t, SeatKeys, "lead", "zmina seat set researcher lead=research-lead")
}

// A file without lead: loads as before: every role an ordinary one.
func TestNoLeadKeyLoadsAsBefore(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n    instances: 2\n  ops:\n    keep: always\n"))
	require.NoError(t, err)

	for _, name := range c.Names() {
		assert.Empty(t, c.Roles[name].Lead, name)
	}
}

func TestSeatSetLead(t *testing.T) {
	path := write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  research-lead:\n  researcher:\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("researcher", map[string]string{"lead": "research-lead"}))
	require.NoError(t, e.Save())

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "research-lead", c.Roles["researcher"].Lead)

	require.NoError(t, e.Set("researcher", map[string]string{"lead": "dispatcher"}))
	assert.ErrorContains(t, e.Save(), "is the dispatcher", "a save checks the file it writes")
}
