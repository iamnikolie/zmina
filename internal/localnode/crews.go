package localnode

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/usage"
)

// MeshDir is this machine's (this user's) node: ~/.zmina/mesh.
func MeshDir() string { return crew.ExpandHome("~/.zmina/mesh") }

// CrewKeys are this node's crews by the names other nodes use.
func CrewKeys() []string {
	var out []string
	for _, c := range LocalCrews("") {
		out = append(out, c.Key)
	}

	return out
}

// LocalCrew resolves a crew of this node by the name other nodes use; "" is the default crew, or the only one.
func LocalCrew(key string) (usage.Crew, error) {
	crews := LocalCrews("")

	i := slices.IndexFunc(crews, func(c usage.Crew) bool { return c.Key == key })
	if key == "" {
		i = slices.IndexFunc(crews, func(c usage.Crew) bool { return c.Key == "default" })
		if i < 0 && len(crews) == 1 {
			i = 0
		}
	}

	if i < 0 {
		return usage.Crew{}, fmt.Errorf("no crew %q here (crews: %s)", key, strings.Join(CrewKeys(), ", "))
	}

	return crews[i], nil
}

// CrewFileOrg is the org: the crew file at path says, read alone so a file that does not load still tells it; empty for none or a
// file that does not read.
func CrewFileOrg(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	says, _ := crew.OrgOf(raw)

	return says
}

// LocalCrews finds the crews: ~/.zmina/crew.yaml and every ~/.zmina/<name>/crew.yaml, looked up again on each call
// so a new crew shows without a restart; extra is a crew file given with --crew or $ZMINA_CREW.
func LocalCrews(extra string) []usage.Crew {
	var out []usage.Crew

	seen := map[string]bool{}
	add := func(key, path string) {
		if _, err := os.Stat(path); err == nil && !seen[path] {
			seen[path] = true
			out = append(out, usage.Crew{Key: key, Path: path})
		}
	}

	add("default", crew.ExpandHome("~/.zmina/crew.yaml"))

	files, _ := filepath.Glob(crew.ExpandHome("~/.zmina/*/crew.yaml"))
	sort.Strings(files)

	for _, f := range files {
		add(filepath.Base(filepath.Dir(f)), f)
	}

	if extra != "" {
		add(strings.TrimSuffix(filepath.Base(extra), filepath.Ext(extra)), extra)
	}

	return out
}

// NodeHere is this machine's node name, "" when it has none.
func NodeHere() string { return mesh.NameIn(MeshDir()) }

// OrgStore is the organizations' declarations this node holds: ~/.zmina/orgs/<org>/org.json.
func OrgStore() org.Store { return orgops.Store() }
