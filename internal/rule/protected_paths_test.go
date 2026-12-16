package rule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Every protected path names something that is there: a file moved to another package and left behind in the list would
// drop the owner's hold on it without a word. A directory must exist, a prefix must match a file, a file must be one.
func TestProtectedPathsExist(t *testing.T) {
	root := filepath.Join("..", "..")

	for _, x := range protected {
		switch {
		case strings.HasSuffix(x.path, "/"):
			info, err := os.Stat(filepath.Join(root, x.path))
			assert.True(t, err == nil && info.IsDir(), "protected dir %s is not there", x.path)
		case strings.HasSuffix(x.path, "*"):
			hits, _ := filepath.Glob(filepath.Join(root, x.path))
			assert.NotEmpty(t, hits, "protected prefix %s matches no file", x.path)
		default:
			_, err := os.Stat(filepath.Join(root, x.path))
			assert.NoError(t, err, "protected file %s is not there", x.path)
		}
	}

	hits, _ := filepath.Glob(filepath.Join(root, "internal", "reference", "skill", "skill_*.md"))
	assert.NotEmpty(t, hits, "the reference's sections are where isSkillFile looks")

	for _, h := range hits {
		rel, _ := filepath.Rel(root, h)
		assert.True(t, isSkillFile(filepath.ToSlash(rel)), "%s is a section of the reference", rel)
	}
}
