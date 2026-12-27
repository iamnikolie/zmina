package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checker: names a role of the crew; its copies and its old names are the checker too, and a crew with no checker has none.
func TestCheckerIsARoleOfTheCrew(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n  dev:\n  verifier:\n    was: [auditor]\n"

	c, err := LoadStrict(write(t, roles+"checker: verifier\n"))
	require.NoError(t, err)
	assert.True(t, c.CheckerIs("verifier"))
	assert.True(t, c.CheckerIs("verifier#2"))
	assert.True(t, c.CheckerIs("auditor"))
	assert.False(t, c.CheckerIs("dev"))
	assert.False(t, c.CheckerIs(""))

	c, err = LoadStrict(write(t, roles))
	require.NoError(t, err)
	assert.False(t, c.CheckerIs("verifier"), "no checker: nobody is")

	_, err = LoadStrict(write(t, roles+"checker: nobody\n"))
	require.ErrorContains(t, err, "checker:")
}
