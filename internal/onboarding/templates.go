// Package onboarding builds editable, private example crews and runs a local delivery.
package onboarding

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// Scenario describes one editable starting point.
type Scenario struct {
	Name    string `json:"name"`
	Request string `json:"request"`
	Check   string `json:"check"`
	Roles   []Role `json:"roles"`
}

// Role has both a routing description and a concrete first assignment.
type Role struct {
	Name  string `json:"name"`
	About string `json:"about"`
	Start string `json:"start"`
}

// Scenarios returns independent examples. No role starts as part of generation.
func Scenarios() []Scenario {
	return []Scenario{
		{"software", "Show the release date on the project home page.",
			"On main, index.html displays 12 January 2031 and the existing heading is unchanged.",
			[]Role{
				{"developer", "Implements product changes in a local branch.", "Update index.html on a topic branch. Return the commit and the changed paths."},
				{"reviewer", "Checks a proposed revision against the original request.", "Compare the page at the proposed commit to the original. Check the date, heading and changed files before recommending a merge."},
			}},
		{"research", "Compare two possible venues for a team workshop.",
			"Each venue has a capacity, a dated cost and a source in comparison.md. Missing information is marked unknown.",
			[]Role{
				{"researcher", "Extracts facts from approved source material.", "Use the supplied venue briefs to prepare comparison.md. Cite the file and page for each cost and capacity."},
				{"analyst", "Checks comparisons and identifies unsupported claims.", "Match each figure in comparison.md to the source material. List missing evidence and explain any preference."},
			}},
		{"publishing", "Draft a short announcement of the new opening hours.",
			"announcement.md gives the time zone, effective date and hours in under 100 words. It stays local for approval.",
			[]Role{
				{"writer", "Drafts audience-facing copy from approved facts.", "Use the supplied schedule to draft announcement.md. Ask for the effective date if it is missing."},
				{"editor", "Verifies facts, length and clarity before publication.", "Compare announcement.md to the schedule. Check the word count and flag ambiguous hours. Leave publication to the owner."},
			}},
	}
}

var validName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// Generate creates the directory exclusively. Publish the crew file last so a
// failed write leaves no loadable crew pointing at missing role documents.
func Generate(scenario, destination, name string) (*crew.Crew, error) {
	for _, sample := range Scenarios() {
		if sample.Name == scenario {
			if name == "" {
				name = sample.Name + "-" + strings.ToLower(rand.Text()[:10])
			}
			if !validName.MatchString(name) {
				return nil, errors.New("use a crew name of 1–31 lowercase letters, digits or hyphens, beginning with a letter")
			}
			return sample.create(destination, name)
		}
	}
	return nil, fmt.Errorf("unknown template %q, see zmina template list", scenario)
}

func (s Scenario) create(destination, name string) (*crew.Crew, error) {
	if destination == "" || strings.ContainsAny(destination, "\r\n") || containsParent(destination) {
		return nil, errors.New("use a new directory without parent traversal")
	}
	abs, err := filepath.Abs(destination)
	if err != nil {
		return nil, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return nil, fmt.Errorf("template parent: %w", err)
	}
	dir := filepath.Join(parent, filepath.Base(abs))
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, fmt.Errorf("use a new directory: %w", err)
	}
	if err := fsx.SyncDir(parent); err != nil {
		return nil, err
	}
	namespace := filepath.Join(dir, "namespace")
	for _, sub := range []string{"work", "namespace"} {
		if err := fsx.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			return nil, err
		}
	}
	seats := map[string]map[string]string{}
	dispatcher := Role{"dispatcher", "Turns owner requests into checked deliverables.", "Record the request and its success criterion. Assign " + s.Roles[0].Name + " to produce the draft and " + s.Roles[1].Name + " to check it. Return evidence to the owner."}
	for _, role := range append([]Role{dispatcher}, s.Roles...) {
		roleDir := filepath.Join(dir, "agents", role.Name)
		if err := fsx.MkdirAll(roleDir, 0700); err != nil {
			return nil, err
		}
		doc := fmt.Sprintf("# %s\n\n%s\n\n%s\n\n## Example request\n\n%s\n\n## Acceptance\n\n%s\n\nKeep work local. Obtain owner approval before any external action.\n", role.Name, role.About, role.Start, s.Request, s.Check)
		if err := fsx.CreateFile(filepath.Join(roleDir, "AGENT.md"), []byte(doc), 0600); err != nil {
			return nil, err
		}
		keep := "manual"
		if role.Name == dispatcher.Name {
			keep = "always"
		}
		seats[role.Name] = map[string]string{"keep": keep, "about": role.About, "boot": "Read ../agents/" + role.Name + "/AGENT.md. " + role.Start}
	}
	body, err := yaml.Marshal(map[string]any{
		"name": name, "prefix": name + "-", "spare": true, "namespace": namespace, "dir": "work",
		"dispatcher": dispatcher.Name, "roles": seats, "memory": "off",
	})
	if err != nil {
		return nil, err
	}
	guide := fmt.Sprintf("# %s\n\n%s\n\n%s\n\n## Before first use\n\n"+
		"1. Edit crew.yaml and agents/*/AGENT.md. Keep the name and session prefix unique. If you move this directory, update the absolute namespace.\n"+
		"2. Place approved inputs under work/. The namespace is empty. No credentials were copied.\n"+
		"3. From this directory inspect the ledger with `zmina --crew ./crew.yaml work ls --all`. Try `zmina demo` for an independent offline delivery.\n"+
		"4. Review the runtime and authorization before starting any roles. The dispatcher is always kept when running. The other roles are manual. This standby crew has no ticker.\n"+
		"5. Commit the crew file, a crew starts only from a committed one: `git init`, then `git add crew.yaml agents README.md`, then `git commit -m \"Add the crew\"`. Keep namespace/ out of git: a login is stored there.\n", s.Name, s.Request, s.Check)
	if err := fsx.CreateFile(filepath.Join(dir, "README.md"), []byte(guide), 0600); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "crew.yaml")
	if err := fsx.CreateFile(path, body, 0600); err != nil {
		return nil, err
	}
	return crew.LoadFileFor(path, "offline")
}

func containsParent(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}
