package rule

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// A protected file can still exist after the code that required approval moved out.
func TestOwnerChecksStayInProtectedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	want := map[string]bool{
		"PriorityMode": true, "PriorityFor": true, "PriorityOthers": true,
		"OwnerHand": true, "OwnerHandIn": true, "OwnerHandAs": true,
		"AskStore": true, "PutAnswer": true, "RuleEnv": true, "PluginVoice": true,
		"AfterMergeWords": true, "ActionPush": true, "MeshTransport": true, "RecordTask": true, "BranchReviewOf": true,
	}
	for _, pattern := range []string{"cli/*.go", "cli/*/*.go", "cli/ops/*/*.go", "taskproof/*.go"} {
		files, err := filepath.Glob(filepath.Join(root, "internal", pattern))
		require.NoError(t, err)
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			require.NoError(t, err)
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !want[fn.Name.Name] {
					continue
				}
				rel, err := filepath.Rel(root, path)
				require.NoError(t, err)
				assert.NotEmpty(t, protectedWhy(filepath.ToSlash(rel)), "%s in %s needs owner approval", fn.Name, rel)
				delete(want, fn.Name.Name)
			}
		}
	}
	assert.Empty(t, want, "missing owner checks")
}
