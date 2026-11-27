package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Remote Control: a role's own key, else the dispatcher is open, else the crew's key, else open. A Codex role never is,
// and a copy carries its base role's key.
func TestRemoteControlForGoesByName(t *testing.T) {
	dir := t.TempDir()

	for _, tc := range []struct {
		name, crewKey, body string
		open                map[string]bool
	}{
		{"plain default", "", "  dispatcher:\n  dev:\n", map[string]bool{"dispatcher": true, "dev": true}},
		{"crew key on", "remote_control: true\n", "  dispatcher:\n  dev:\n", map[string]bool{"dispatcher": true, "dev": true}},
		{"crew key off keeps the dispatcher", "remote_control: false\n", "  dispatcher:\n  dev:\n",
			map[string]bool{"dispatcher": true, "dev": false}},
		{"role key wins", "remote_control: true\n",
			"  dispatcher:\n    remote_control: false\n  dev:\n    remote_control: false\n  phone:\n    remote_control: true\n",
			map[string]bool{"dispatcher": false, "dev": false, "phone": true}},
		{"codex never", "remote_control: true\n", "  dispatcher:\n    runtime: codex\n  cx:\n    runtime: codex\n",
			map[string]bool{"dispatcher": false, "cx": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(write(t, "dir: "+dir+"\n"+tc.crewKey+"roles:\n"+tc.body))
			require.NoError(t, err)

			for role, want := range tc.open {
				assert.Equal(t, want, c.RemoteControlFor(c.Roles[role]), role)
			}
		})
	}

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  dev:\n    remote_control: true\n  qa:\n    remote_control: false\n"))
	require.NoError(t, err)
	assert.True(t, c.RemoteControlFor(c.Roles["dev"].Instance(2)), "a copy follows its role")
	assert.False(t, c.RemoteControlFor(c.Roles["qa"].Instance(2)), "a copy of a closed role stays closed")
}
