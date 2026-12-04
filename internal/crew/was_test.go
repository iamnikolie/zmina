package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role's old names stand for it: the name and an instance of it; any other name is itself.
func TestWasNamesTheRole(t *testing.T) {
	c := loadFor(t, "namespace: /ns\nroles:\n  dispatcher: {}\n  analyst: {was: [analyst-beta, scribe]}\n  dev: {}\n", "")

	assert.Equal(t, map[string]string{"analyst-beta": "analyst", "scribe": "analyst"}, c.Was())
	assert.Equal(t, "analyst", c.Canonical("analyst-beta"))
	assert.Equal(t, "analyst", c.Canonical("scribe"))
	assert.Equal(t, "analyst#2", c.Canonical("analyst-beta#2"), "an instance of an old name is the role's")
	assert.Equal(t, "analyst", c.Canonical("analyst"))
	assert.Equal(t, "dev", c.Canonical("dev"))
	assert.Equal(t, "nobody", c.Canonical("nobody"))
	assert.Equal(t, "analyst-beta#x", c.Canonical("analyst-beta#x"), "not an instance")
	assert.Empty(t, c.Warnings)
}

// A crew file without was: has no old names and reads as before.
func TestNoWasNoOldNames(t *testing.T) {
	c := loadFor(t, "namespace: /ns\nroles:\n  dispatcher: {}\n  dev: {}\n", "")

	assert.Nil(t, c.Was())
	assert.Nil(t, c.Roles["dev"].Was)
	assert.Equal(t, "dev-beta", c.Canonical("dev-beta"))
	assert.Equal(t, "", Rename(nil, ""))
}

// An old name that would read as two things is a load error naming it.
func TestWasRefusesWhatReadsTwice(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	for _, tc := range []struct{ roles, want string }{
		{"  dev: {was: [Dev Beta]}\n", `role dev: was "Dev Beta": an old name is written as a role name`},
		{"  dev: {was: [dev]}\n", `role dev: was "dev": a role is not its own old name`},
		{"  dev: {was: [ops]}\n  ops: {}\n", `role dev: was "ops": ops is a role of this crew`},
		{"  dev: {was: [old, old]}\n", `role dev: was "old" is listed twice`},
		{"  dev: {was: [old]}\n  ops: {was: [old]}\n", `role ops: was "old" is already role dev's old name`},
		{"  dev: {was: [dev-beta#2]}\n", `role dev: was "dev-beta#2": an old name is written as a role name`},
	} {
		_, err := Load(write(t, "namespace: /ns\nroles:\n  dispatcher: {}\n"+tc.roles))
		require.Error(t, err, tc.roles)
		assert.ErrorContains(t, err, tc.want, tc.roles)
	}
}
