package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rules: is off for every kind unless the file names it; a block gives each kind it names its mode.
func TestRulesKey(t *testing.T) {
	c, err := Load(write(t, loopRoles))
	require.NoError(t, err)

	for _, k := range RuleKinds {
		assert.Equal(t, RuleOff, c.Rules.Mode(k), k)
	}

	assert.Empty(t, c.Rules.Set())
	assert.Equal(t, "none", c.Rules.String())

	c, err = Load(write(t, "rules: off\n"+loopRoles))
	require.NoError(t, err)
	assert.Empty(t, c.Rules.Set())

	c, err = Load(write(t, "rules: {seat: on, accept: shadow, crew-sync: off}\n"+loopRoles))
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, RuleShadow, c.Rules.Mode("accept"))
	assert.Equal(t, RuleOn, c.Rules.Mode("seat"))
	assert.Equal(t, RuleOff, c.Rules.Mode("crew-sync"))
	assert.Equal(t, RuleOff, c.Rules.Mode("priority"))
	assert.Equal(t, RuleOff, c.Rules.Mode("deploy"), "a kind there is none of is off")
	assert.Equal(t, []string{"accept shadow", "seat on"}, c.Rules.Set())
}

// A kind or a mode rules: does not know fails the load: a mistyped one would decide other than the owner wrote.
func TestRulesRefusesWhatItCannotRead(t *testing.T) {
	for body, says := range map[string]string{
		"rules: on\n":                         `rules: "on": want off or`,
		"rules: [accept]\n":                   "rules: want off or",
		"rules: {deploy: on}\n":               `rules has no kind "deploy" (accept, crew-sync, seat, priority)`,
		"rules: {accept: yes}\n":              `rules accept: "yes" is no mode: off, shadow or on`,
		"rules: {accept: [on]}\n":             "rules accept is one mode",
		"rules:\n  seat: on\n  seat: off\n":   "rules names seat twice",
		"rules: {accept: shadow, Accept: on}": `rules has no kind "Accept"`,
	} {
		_, err := Load(write(t, body+"\n"+loopRoles))
		assert.ErrorContains(t, err, says, body)
	}
}

// RulesChange names a change of rules: between two files, and only that.
func TestRulesChange(t *testing.T) {
	was := []byte("rules: {accept: shadow}\n" + loopRoles)

	assert.Empty(t, RulesChange(was, []byte("rules: {accept: shadow, seat: off}\n"+loopRoles)), "an off kind written out is no change")
	assert.Empty(t, RulesChange([]byte(loopRoles), []byte("rules: off\n"+loopRoles)))
	assert.Equal(t, "it changes rules: accept shadow to accept on", RulesChange(was, []byte("rules: {accept: on}\n"+loopRoles)))
	assert.Equal(t, "it changes rules: none to accept shadow", RulesChange([]byte(loopRoles), was))
	assert.Equal(t, "it may change rules: (one of the files does not read)", RulesChange(was, []byte("rules: {accept: maybe}\n")))
}
