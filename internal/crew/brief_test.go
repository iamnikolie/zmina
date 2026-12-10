package crew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A task's working brief is kept where the crew keeps its tasks, under the crew's own folder, also when the crew file is a link
// into a git clone: never next to the file inside the clone, where an uncommitted file would hold every start.
func TestBriefIsUnderTheCrewsFolderNotTheClone(t *testing.T) {
	clone := newClone(t)
	file := filepath.Join(clone, "crew", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
	require.NoError(t, os.WriteFile(file, []byte("namespace: /ns\nclaude: claude\nroles:\n  dispatcher: {}\n  dev: {}\n"), 0o644))
	testgit.Run(t, clone, "add", "crew/crew.yaml")
	testgit.Run(t, clone, "commit", "-q", "-m", "crew")

	home := t.TempDir()
	link := filepath.Join(home, "crew.yaml")
	require.NoError(t, os.Symlink(file, link))

	c, err := Load(link)
	require.NoError(t, err)

	brief := c.Layout().Brief("T-1")
	assert.Equal(t, filepath.Join(home, "notes", "T-1", "brief.md"), brief)
	assert.Equal(t, filepath.Dir(c.Layout().Tasks()), filepath.Dir(filepath.Dir(filepath.Dir(brief))), "beside tasks/")
	assert.False(t, strings.HasPrefix(brief, clone+string(filepath.Separator)), brief)

	// Written there, it leaves the clone clean.
	require.NoError(t, os.MkdirAll(filepath.Dir(brief), 0o700))
	require.NoError(t, os.WriteFile(brief, []byte("brief"), 0o600))
	assert.Empty(t, testgit.Run(t, clone, "status", "--porcelain"))
}
