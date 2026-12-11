package lesson

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/stretchr/testify/require"
)

func TestLessonShareBindsDestinationAndProtectsLocalHistory(t *testing.T) {
	x := Export{ID: "LS-1", Place: "alpha/web", Commit: strings.Repeat("3", 40), Applies: Every, Rule: "Name the check.", Probe: "fresh"}
	require.NoError(t, x.Check(&crew.Crew{}, x.Place, x.ID, x.Probe))
	require.Error(t, x.Check(&crew.Crew{}, x.Place, x.ID, "stale"))
	require.Error(t, x.Check(&crew.Crew{}, "alpha/other", x.ID, x.Probe))
	receipt := x.Receipt("alpha/ops", "dev")
	require.NotEqual(t, receipt, x.Receipt("alpha/ops", "ops"))
	require.NotEqual(t, receipt, x.Receipt("alpha/other", "dev"))
	altered := x
	altered.Rule = "Name the check!"
	require.NotEqual(t, receipt, altered.Receipt("alpha/ops", "dev"))
	altered.Rule = "Contact user@private-company.net"
	require.Error(t, altered.Check(&crew.Crew{}, x.Place, x.ID, x.Probe))
	dir := filepath.Join(t.TempDir(), "lessons", "items")
	s := Store{Dir: dir}
	now := time.Now()
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Dir(dir)))
	_, _, err := s.Receive(x, "alpha/ops", "dev", receipt, now)
	require.ErrorContains(t, err, "unsafe")
	require.NoError(t, os.Remove(filepath.Dir(dir)))
	old, err := s.Add(Lesson{Role: "other", Rule: "name the check"}, now)
	require.NoError(t, err)
	old.State = Reverted
	require.NoError(t, s.Put(old))
	_, _, err = s.Receive(x, "alpha/ops", "dev", receipt, now)
	require.ErrorContains(t, err, "reverted")
}
