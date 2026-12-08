package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// realTemp is a temp dir by its real path (on macOS the temp dir is below a link), so a test sees no link it did
// not make.
func realTemp(t *testing.T) string {
	t.Helper()

	d, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	return d
}

// skill is a SKILL.md naming name.
func skill(name string) string { return "---\nname: " + name + "\ndescription: x\n---\nbody\n" }

// Codex finds a user skill at any depth below its root, to six folders down: a skill in a grouping folder is switched
// off as one at the top is; one below a dot folder, or deeper than Codex looks, is not a skill.
func TestSkillNamesFindsNestedSkills(t *testing.T) {
	root := realTemp(t)

	write(t, root, "top/SKILL.md", skill("top"))
	write(t, root, "group/notes/SKILL.md", skill("notes"))
	write(t, root, "group/inner/deeper/SKILL.md", skill("deeper"))
	write(t, root, "1/2/3/4/5/6/SKILL.md", skill("six-down"))
	write(t, root, "1/2/3/4/5/6/7/SKILL.md", skill("seven-down"))
	write(t, root, "group/.hidden/x/SKILL.md", skill("hidden"))
	write(t, root, "group/notes/README.md", "x")

	names, err := skillNames(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"top", "notes", "deeper", "six-down"}, names)
}

// A root that is a link, and a folder linked in below a root, are walked as Codex walks them (a linked folder named by
// its real folder when its SKILL.md names none); a link to a SKILL.md file is not followed, and a loop of links is
// walked once.
func TestSkillNamesFollowsLinkedFolders(t *testing.T) {
	base := realTemp(t)

	write(t, base, "elsewhere/group/notes/SKILL.md", skill("notes"))
	require.NoError(t, os.Symlink(filepath.Join(base, "elsewhere"), filepath.Join(base, "agents")))

	names, err := skillNames(filepath.Join(base, "agents"))
	require.NoError(t, err)
	assert.Equal(t, []string{"notes"}, names, "a linked root")

	root := filepath.Join(base, "skills")
	write(t, base, "shared/real-name/SKILL.md", "---\ndescription: x\n---\n")
	write(t, base, "loose.md", skill("loose"))
	write(t, root, "plain/SKILL.md", skill("plain"))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "group"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(base, "shared", "real-name"), filepath.Join(root, "group", "linked")))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "filelink"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(base, "loose.md"), filepath.Join(root, "filelink", "SKILL.md")))
	require.NoError(t, os.Symlink(root, filepath.Join(root, "group", "loop")))

	names, err = skillNames(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"plain", "real-name"}, names)
}

// A skill below a folder with a plugin manifest is named <plugin>:<name>, as Codex names it: the manifest's name, else
// that folder's; a skill reached by a link takes the namespace of the manifest above its real folder.
func TestSkillNamesQualifiesPluginSkills(t *testing.T) {
	base := realTemp(t)
	root := filepath.Join(base, "skills")

	write(t, root, "vendor/.codex-plugin/plugin.json", `{"name": "acme", "version": "1"}`)
	write(t, root, "vendor/skills/search/SKILL.md", skill("search"))
	write(t, root, "blank/.claude-plugin/plugin.json", `{"name": " "}`)
	write(t, root, "blank/skills/fetch/SKILL.md", skill("fetch"))
	write(t, root, "bad/.codex-plugin/plugin.json", `{"name": null}`)
	write(t, root, "bad/skills/tidy/SKILL.md", skill("tidy"))

	write(t, base, "plugins/tools/.codex-plugin/plugin.json", `{"name": "tools"}`)
	write(t, base, "plugins/tools/skills/lint/SKILL.md", skill("lint"))
	require.NoError(t, os.Symlink(filepath.Join(base, "plugins", "tools", "skills", "lint"), filepath.Join(root, "lint")))

	names, err := skillNames(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"acme:search", "blank:fetch", "tidy", "tools:lint"}, names)
}

// A skill's name is its front matter's name: read as YAML, put on one line, as Codex reads it: an inline comment, a
// block scalar, quotes and escapes are YAML's; front matter Codex repairs (a plain value holding ": ") is repaired; a
// name that is not there or empty, front matter that is not there or does not read, give the folder's name.
func TestSkillNameReadsTheFrontMatterAsYAML(t *testing.T) {
	for _, c := range []struct{ why, text, want string }{
		{"plain", "---\nname: notes\ndescription: x\n---\n", "notes"},
		{"inline comment", "---\nname: notes # personal helper\ndescription: Notes helper\n---\n", "notes"},
		{"folded block scalar", "---\nname: >-\n  notes\ndescription: x\n---\n", "notes"},
		{"literal block scalar", "---\nname: |\n  my\n  notes\ndescription: x\n---\n", "my notes"},
		{"double quotes and escapes", "---\nname: \"no\\x74es\"\ndescription: x\n---\n", "notes"},
		{"single quotes", "---\nname: 'it''s'\ndescription: x\n---\n", "it's"},
		{"quoted hash", "---\nname: \"a # b\"\ndescription: x\n---\n", "a # b"},
		{"spaces made one", "---\nname: \"  my\\tnotes  \"\ndescription: x\n---\n", "my notes"},
		{"CRLF", "---\r\nname: notes\r\ndescription: x\r\n---\r\n", "notes"},
		{"repaired prose", "---\nname: notes # mine\ndescription: Build for AWS: ECS\n---\n", "notes"},
		{"repaired name", "---\nname: notes: v2\ndescription: x\n---\n", "notes: v2"},
		{"name after other keys", "---\ndescription: x\nmetadata:\n  name: inner\nname: notes\n---\n", "notes"},
		{"no name", "---\ndescription: x\n---\n", "folder"},
		{"empty name", "---\nname: \"\"\ndescription: x\n---\n", "folder"},
		{"null name", "---\nname: ~\ndescription: x\n---\n", "folder"},
		{"no front matter", "name: notes\n", "folder"},
		{"unclosed", "---\nname: notes\n", "folder"},
		{"repaired flow-like value", "---\nname: [notes\ndescription: x\n---\n", "[notes"},
		{"YAML that does not read", "---\nname: notes\n- item\n---\n", "folder"},
	} {
		t.Run(c.why, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "folder/SKILL.md", c.text)
			assert.Equal(t, c.want, skillName(filepath.Join(dir, "folder", "SKILL.md")))
		})
	}
}

// Codex's walk stops at its bounds: a root with more folders than it reads gives only the skills of those it read.
func TestSkillNamesStopsWhereCodexStops(t *testing.T) {
	root := realTemp(t)

	for i := range codexSkillDirs + 5 {
		write(t, root, fmt.Sprintf("d%05d/SKILL.md", i), skill(fmt.Sprintf("s%d", i)))
	}

	names, err := skillNames(root)
	require.NoError(t, err)
	assert.Len(t, names, codexSkillDirs-1, "the root counts as one of its folders")
	assert.Contains(t, names, "s0")
	assert.NotContains(t, names, fmt.Sprintf("s%d", codexSkillDirs+4))
}

// skillNames are the names Codex gives the skills of a user skills root (codexSkills).
func skillNames(root string) ([]string, error) {
	skills, err := codexSkills(root)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(skills))
	for _, s := range skills {
		names = append(names, s.Name)
	}

	return names, nil
}
