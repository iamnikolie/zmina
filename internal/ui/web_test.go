package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTheBoardPageIsBuiltFromItsSources: the board page in static/ is built from web/ (make ui-build), and the build
// writes static/app/source.sum, the sha256 of the sources it was built from (web/stamp.mjs). A change under web/ that
// was not built shows here, without Node.
func TestTheBoardPageIsBuiltFromItsSources(t *testing.T) {
	web := filepath.Join("..", "..", "web")

	var files []string

	require.NoError(t, filepath.WalkDir(filepath.Join(web, "src"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		rel, err := filepath.Rel(web, p)
		files = append(files, filepath.ToSlash(rel))

		return err
	}))

	files = append(files, "index.html", "package.json", "package-lock.json", "tsconfig.json", "vite.config.ts")
	sort.Strings(files)

	h := sha256.New()

	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(web, filepath.FromSlash(f)))
		require.NoError(t, err)

		h.Write([]byte(f + "\x00"))
		h.Write(b)
		h.Write([]byte{0})
	}

	built, err := os.ReadFile(filepath.Join("static", "app", "source.sum"))
	require.NoError(t, err, "the board page is not built: make ui-build")
	require.Equal(t, hex.EncodeToString(h.Sum(nil)), strings.TrimSpace(string(built)),
		"web/ changed since the board page was built: make ui-build, and commit internal/ui/static with it")
}
