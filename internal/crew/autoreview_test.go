package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const autoReviewRoles = "namespace: /ns\nroles:\n  dispatcher:\n  dev:\n  reviewer:\n"

const autoReviewRoutes = "routes:\n  - review: {first: reviewer, again: [dev]}\n  - pool: {seats: [dev]}\n"

// auto_review is off unless the crew file names it; on has two rounds.
func TestAutoReviewKey(t *testing.T) {
	c, err := Load(write(t, autoReviewRoutes+autoReviewRoles))
	require.NoError(t, err)
	assert.Zero(t, c.AutoReview.Rounds)
	assert.Zero(t, c.AutoReviewRounds(), "off unless the file says so")

	for body, want := range map[string]int{
		"auto_review: on\n":              2,
		"auto_review: true\n":            2,
		"auto_review: off\n":             0,
		"auto_review: false\n":           0,
		"auto_review: {rounds: 1}\n":     1,
		"auto_review:\n  rounds: 5\n":    5,
		"auto_review: {}\n":              2,
		"auto_review: {rounds: \"3\"}\n": 3,
	} {
		c, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.AutoReviewRounds(), body)
		assert.Empty(t, c.Warnings, body)
	}
}

func TestAutoReviewRefusesWhatItCannotRead(t *testing.T) {
	for _, body := range []string{
		"auto_review: maybe\n",
		"auto_review: {rounds: 0}\n",
		"auto_review: {rounds: 6}\n",
		"auto_review: {rounds: many}\n",
		"auto_review: {round: 2}\n",
		"auto_review: [on]\n",
	} {
		_, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		assert.ErrorContains(t, err, "auto_review", body)
	}
}

// With no review rule in the routes there is nobody to pick the reviewer: the key does nothing.
func TestAutoReviewIsInertWithoutAReviewRule(t *testing.T) {
	for _, routes := range []string{"", "routes:\n  - pool: {seats: [dev]}\n"} {
		c, err := Load(write(t, "auto_review: on\n"+routes+autoReviewRoles))
		require.NoError(t, err)
		assert.Equal(t, 2, c.AutoReview.Rounds, "the key is read")
		assert.Zero(t, c.AutoReviewRounds(), "and does nothing")

		_, ok := c.ReviewRule()
		assert.False(t, ok)
	}

	c, err := Load(write(t, "auto_review: on\n"+autoReviewRoutes+autoReviewRoles))
	require.NoError(t, err)

	rule, ok := c.ReviewRule()
	require.True(t, ok)
	assert.Equal(t, "reviewer", rule.First)
	assert.Equal(t, []string{"dev"}, rule.Again)
}

// verify is off unless the block says so; the scalar on leaves it off, and it needs the loop on to do anything.
func TestAutoReviewVerifyKey(t *testing.T) {
	for body, want := range map[string]bool{
		"auto_review: on\n":                          false,
		"auto_review: {rounds: 2}\n":                 false,
		"auto_review: {verify: off}\n":               false,
		"auto_review: {verify: on}\n":                true,
		"auto_review:\n  rounds: 3\n  verify: yes\n": true,
	} {
		c, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.AutoReviewVerify(), body)
		assert.Equal(t, want, c.AutoReview.Verify, body)
	}

	c, err := Load(write(t, "auto_review: {verify: on}\n"+autoReviewRoles))
	require.NoError(t, err)
	assert.False(t, c.AutoReviewVerify(), "no review rule: the loop is off, and verify with it")

	for _, body := range []string{"auto_review: {verify: maybe}\n", "auto_review: {verfy: on}\n"} {
		_, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		assert.ErrorContains(t, err, "auto_review", body)
	}
}

// plant is off unless the block names it, takes a number from 2 to 100, and needs verify: the planted defect is taken out of the
// findings by the verify, and without one it would reach the author.
func TestAutoReviewPlantKey(t *testing.T) {
	for body, want := range map[string]int{
		"auto_review: on\n":                                       0,
		"auto_review: {verify: on}\n":                             0,
		"auto_review: {verify: on, plant: off}\n":                 0,
		"auto_review: {verify: on, plant: 10}\n":                  10,
		"auto_review: {plant: 2, verify: on}\n":                   2,
		"auto_review:\n  verify: on\n  plant: 100\n  rounds: 3\n": 100,
		"auto_review: {verify: off, plant: off}\n":                0,
	} {
		c, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.AutoReviewPlant(), body)
	}

	c, err := Load(write(t, "auto_review: {verify: on, plant: 10}\n"+autoReviewRoles))
	require.NoError(t, err)
	assert.Zero(t, c.AutoReviewPlant(), "no review rule: the loop is off, and the plant with it")

	for body, want := range map[string]string{
		"auto_review: {verify: on, plant: 1}\n":   "plant is off or a number from 2 to 100",
		"auto_review: {verify: on, plant: 101}\n": "plant is off or a number from 2 to 100",
		"auto_review: {verify: on, plant: on}\n":  "plant is off or a number from 2 to 100",
		"auto_review: {plant: 10}\n":              "plant needs verify: on",
		"auto_review: {verify: off, plant: 5}\n":  "plant needs verify: on",
	} {
		_, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		assert.ErrorContains(t, err, want, body)
	}
}

// sample is off unless the block names it, takes a number from 2 to 20, and does nothing without the loop.
func TestAutoReviewSampleKey(t *testing.T) {
	for body, want := range map[string]int{
		"auto_review: on\n":                          0,
		"auto_review: {sample: off}\n":               0,
		"auto_review: {sample: 4}\n":                 4,
		"auto_review: {rounds: 3, sample: 2}\n":      2,
		"auto_review:\n  verify: on\n  sample: 20\n": 20,
	} {
		c, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.AutoReviewSample(), body)
	}

	c, err := Load(write(t, "auto_review: {sample: 4}\n"+autoReviewRoles))
	require.NoError(t, err)
	assert.Zero(t, c.AutoReviewSample(), "no review rule: the loop is off, and the sample with it")

	for _, body := range []string{"auto_review: {sample: 1}\n", "auto_review: {sample: 21}\n", "auto_review: {sample: on}\n"} {
		_, err := Load(write(t, body+autoReviewRoutes+autoReviewRoles))
		assert.ErrorContains(t, err, "sample is off or a number from 2 to 20", body)
	}
}
