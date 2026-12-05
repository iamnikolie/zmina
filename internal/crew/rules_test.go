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

// rules.seat.max: seat written as a block gives its mode and the most instances the seat rule may bring a role to.
func TestRulesSeatMax(t *testing.T) {
	c, err := Load(write(t, "rules: {accept: shadow, seat: {mode: shadow, max: 4}}\n"+loopRoles))
	require.NoError(t, err)
	assert.Equal(t, RuleShadow, c.Rules.Mode("seat"))
	assert.Equal(t, 4, c.Rules.SeatMax())
	assert.Equal(t, []string{"accept shadow", "seat shadow max 4"}, c.Rules.Set())

	c, err = Load(write(t, "rules: {seat: shadow}\n"+loopRoles))
	require.NoError(t, err)
	assert.Equal(t, 0, c.Rules.SeatMax(), "a mode alone sets no max")

	for body, says := range map[string]string{
		"rules: {seat: {max: 3}}\n":                     "rules seat: {mode: off|shadow|on, max: <n>}: no mode",
		"rules: {seat: {mode: shadow, max: 0}}\n":       `rules seat max: "0": a whole number of instances, 1 to 9`,
		"rules: {seat: {mode: shadow, max: 10}}\n":      `rules seat max: "10"`,
		"rules: {seat: {mode: shadow, max: two}}\n":     `rules seat max: "two"`,
		"rules: {seat: {mode: shadow, cap: 3}}\n":       `rules seat has no key "cap" (mode, max)`,
		"rules: {seat: {mode: maybe, max: 3}}\n":        `rules seat: "maybe" is no mode`,
		"rules: {accept: {mode: shadow, max: 3}}\n":     "rules accept is one mode",
		"rules:\n  seat: {mode: shadow, mode: on}\n":    "mode twice",
		"rules: {seat: {mode: shadow, max: 3, max: 4}}": "max twice",
	} {
		_, err := Load(write(t, body+"\n"+loopRoles))
		assert.ErrorContains(t, err, says, body)
	}
}

// A change of rules.seat.max is a change of rules:, the kind off too.
func TestRulesChangeSeatMax(t *testing.T) {
	was := []byte("rules: {seat: {mode: shadow, max: 2}}\n" + loopRoles)
	assert.Equal(t, "it changes rules: seat shadow max 2 to seat shadow max 3",
		RulesChange(was, []byte("rules: {seat: {mode: shadow, max: 3}}\n"+loopRoles)))
	assert.Empty(t, RulesChange(was, []byte("rules:\n  seat:\n    max: 2\n    mode: shadow\n"+loopRoles)))
	assert.Contains(t, RulesChange([]byte("rules: {seat: {mode: off, max: 2}}\n"+loopRoles),
		[]byte("rules: {seat: {mode: off, max: 5}}\n"+loopRoles)), "seat off max 2")
}

// rules.criteria names the kinds read by meaning, criteria:<kind>, and rules.pings caps their samples a day.
func TestRulesCriteriaAndPings(t *testing.T) {
	c, err := Load(write(t, "rules: {accept: shadow, criteria: {card: on, spec: shadow, old: off}, pings: 3}\n"+loopRoles))
	require.NoError(t, err)
	assert.Equal(t, RuleOn, c.Rules.Mode("criteria:card"))
	assert.Equal(t, RuleShadow, c.Rules.Mode("criteria:spec"))
	assert.Equal(t, RuleOff, c.Rules.Mode("criteria:old"))
	assert.Equal(t, RuleOff, c.Rules.Mode("criteria:other"), "a kind the block does not name is off")
	assert.Equal(t, RuleOff, c.Rules.Mode("card"), "a criteria kind is named criteria:<kind>")
	assert.Equal(t, 3, c.Rules.Pings())
	assert.Equal(t, []string{"accept shadow", "criteria:card on", "criteria:spec shadow"}, c.Rules.Set())
	assert.Equal(t, []string{"accept", "crew-sync", "seat", "priority", "criteria:card", "criteria:old", "criteria:spec"}, c.Rules.Kinds())

	c, err = Load(write(t, "rules: {accept: shadow}\n"+loopRoles))
	require.NoError(t, err)
	assert.Equal(t, 0, c.Rules.Pings(), "no pings: none")

	for body, says := range map[string]string{
		"rules: {criteria: on}\n":                     "rules criteria: want {<kind>: off|shadow|on}",
		"rules: {criteria: {Card: on}}\n":             `rules criteria: "Card" is no kind's name`,
		"rules: {criteria: {card: yes}}\n":            `rules criteria card: "yes" is no mode`,
		"rules: {criteria: {card: on, card: off}}\n":  "rules criteria names card twice",
		"rules: {pings: -1}\n":                        `rules pings: "-1": a whole number of pings a day, 0 to 50`,
		"rules: {pings: 51}\n":                        `rules pings: "51"`,
		"rules: {pings: many}\n":                      `rules pings: "many"`,
		"rules:\n  pings: 1\n  pings: 2\n":            "rules names pings twice",
		"rules: {criteria: {a: on}, criteria: {}}\n":  "rules names criteria twice",
		"rules: {criteria:card: on}\n":                `rules has no kind "criteria:card"`,
	} {
		_, err := Load(write(t, body+"\n"+loopRoles))
		assert.ErrorContains(t, err, says, body)
	}

	was := []byte("rules: {criteria: {card: shadow}}\n" + loopRoles)
	assert.Equal(t, "it changes rules: criteria:card shadow to criteria:card on",
		RulesChange(was, []byte("rules: {criteria: {card: on}}\n"+loopRoles)))
	assert.Contains(t, RulesChange(was, []byte("rules: {criteria: {card: shadow}, pings: 2}\n"+loopRoles)), "pings 2",
		"a change of pings is a change of rules:")
}
