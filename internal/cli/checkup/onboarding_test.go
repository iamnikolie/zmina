package checkup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/onboarding"
)

func TestTemplatesRejectUnsafeDestinationsAndBadNames(t *testing.T) {
	dir := t.TempDir()
	empty := t.TempDir()
	link := filepath.Join(dir, "linked")
	require.NoError(t, os.Symlink(empty, link))
	for _, path := range []string{empty, link, dir + "/../escaped", filepath.Join(dir, "absent", "nested")} {
		_, err := onboarding.Generate("software", path, "")
		require.Error(t, err)
	}
	entries, err := os.ReadDir(empty)
	require.NoError(t, err)
	require.Empty(t, entries)
	bad := filepath.Join(dir, "bad")
	_, err = onboarding.Generate("unknown", bad, "")
	require.Error(t, err)
	_, err = onboarding.Generate("software", bad, "bad\nname")
	require.Error(t, err)
	require.NoDirExists(t, bad)
	a, err := onboarding.Generate("research", filepath.Join(dir, "first"), "")
	require.NoError(t, err)
	b, err := onboarding.Generate("research", filepath.Join(dir, "second"), "")
	require.NoError(t, err)
	require.NotEqual(t, a.Prefix, b.Prefix)
	require.NotEqual(t, a.Namespace, b.Namespace)
}
