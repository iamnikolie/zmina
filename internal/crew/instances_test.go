package crew

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstancesKey(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n    instances: 6\n  ops:\n"))
	require.NoError(t, err)
	assert.Equal(t, 6, c.Roles["dev"].Instances)
	assert.Equal(t, 6, c.Roles["dev"].Instance(3).Instances, "a copy carries its role's key")
	assert.Zero(t, c.Roles["ops"].Instances, "an ordinary role by default")

	for _, w := range c.Warnings {
		assert.NotContains(t, w, "instances", "a known key")
	}

	for body, want := range map[string]string{
		"  dev:\n    instances: 10\n":                  "instances is 1 to 9",
		"  dev:\n    instances: -1\n":                  "instances is 1 to 9",
		"  dev:\n    instances: 3\n    keep: always\n": "instances goes with keep: manual",
	} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n"+body))
		assert.ErrorContains(t, err, want, body)
	}

	_, err = Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n    instances: 2\n  dev:\n"))
	assert.ErrorContains(t, err, "the dispatcher has no instances")

	assert.Contains(t, SeatKeys, "instances", "zmina seat set dev instances=6")
}

func TestSeatSetWritesInstancesAsANumber(t *testing.T) {
	path := write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"instances": "3"}))
	require.NoError(t, e.Save(), "an instances seat set wrote loads again")

	raw, _ := os.ReadFile(path)
	assert.Contains(t, string(raw), "instances: 3\n", "a number, unquoted")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, 3, c.Roles["dev"].Instances)

	for _, bad := range []string{"abc", "2.5", "three"} {
		assert.ErrorContains(t, e.Set("dev", map[string]string{"instances": bad}), "instances:", bad)
	}
}
