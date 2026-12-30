package checkup

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

func TestDoctorSaysWhatForbidsBypass(t *testing.T) {
	dir, managed := t.TempDir(), t.TempDir()
	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("dir: "+dir+"\nbypass: on\nroles:\n  dispatcher: {}\n  quiet: {args: [--permission-mode, plan]}\n"), 0o600))

	c, err := crew.Load(file)
	require.NoError(t, err)

	said := func(uid int) []string {
		var out []string

		checkBypass(c, managed, uid, func(name, level, format string, args ...any) {
			out = append(out, name+" "+level+" "+fmt.Sprintf(format, args...))
		})

		return out
	}

	assert.Empty(t, said(501))

	require.Len(t, said(0), 1)
	assert.Contains(t, said(0)[0], "root")

	require.NoError(t, os.MkdirAll(filepath.Join(managed, "managed-settings.d"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(managed, "managed-settings.d", "10.json"), []byte(`{"permissions":{"disableBypassPermissionsMode":"disable"}}`), 0o600))
	require.Len(t, said(501), 1)
	assert.Contains(t, said(501)[0], "10.json forbids bypass")
	assert.Contains(t, said(501)[0], "dispatcher")
	assert.NotContains(t, said(501)[0], "quiet")

	require.NoError(t, c.Layout().WriteBypass(crew.BypassChoice{Choice: crew.BypassOff}))
	assert.Empty(t, said(0), "no role starts in bypass")

	require.NoError(t, os.WriteFile(c.Layout().Bypass(), []byte("{"), 0o600))
	require.Len(t, said(501), 1)
	assert.Contains(t, said(501)[0], "as if it were off")
}
