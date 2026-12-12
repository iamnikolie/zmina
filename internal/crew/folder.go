package crew

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/space"
)

// A seat folder (folder: on a role placed on two or more nodes) is one folder over the nodes of the role's place: the same path
// under the role's dir on each node, kept the same through the organization's shared space, on the crew's shelf
// <crew>/seats/<role>/. The sync itself is internal/seatfolder's; the crew file only says which folder, what it leaves out and
// how big its shelf may grow.

// DefaultFolderMax is what a seat folder's shelf may take when the role sets no folder_max.
const DefaultFolderMax int64 = 200 << 20

// SeatFolder is a role's folder: as the load took it.
type SeatFolder struct {
	// Rel is the folder relative to the role's dir, cleaned, with '/' between its segments.
	Rel string
	// Skip are the folder_skip globs, relative to the folder.
	Skip []string
	// Max is what the folder's shelf may take: folder_max, else DefaultFolderMax.
	Max int64
}

// Folder is the role's seat folder, and whether the load took one.
func (c *Crew) Folder(r *Role) (SeatFolder, bool) {
	if r == nil {
		return SeatFolder{}, false
	}

	f, ok := c.folders[r.Name]

	return f, ok
}

// FolderPath is the role's seat folder on this node: its dir joined with folder:. Empty for a role with none.
func (c *Crew) FolderPath(r *Role) string {
	f, ok := c.Folder(r)
	if !ok {
		return ""
	}

	return filepath.Join(r.Dir, filepath.FromSlash(f.Rel))
}

// Foldered are the roles whose folder: the load took, in the crew's order.
func (c *Crew) Foldered() []string {
	var out []string

	for _, name := range c.Names() {
		if _, ok := c.Folder(c.Roles[name]); ok {
			out = append(out, name)
		}
	}

	return out
}

// folderRefusal says why a role's folder: is not taken, "" when it is.
func (c *Crew) folderRefusal(r *Role) string {
	rel := filepath.ToSlash(strings.TrimSpace(r.Folder))

	switch {
	case c.Org == "":
		return "the crew's file says no org:, and the folder is carried through its organization's shared space"
	case r.Name == c.Dispatcher:
		return "the dispatcher has no seat folder"
	case r.Temp():
		return "a temporary role is this node's alone; it has no folder on another"
	case r.Instances > 1:
		return fmt.Sprintf("a pool (instances: %d) is many copies on one node; a seat folder is one role's over its nodes", r.Instances)
	case len(c.distinctPlaces(r)) < 2:
		return "its place lists fewer than two nodes of the file, so there is no other node to share the folder with"
	case filepath.IsAbs(r.Folder) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "~"):
		return fmt.Sprintf("%q is absolute: the folder is a path under the role's dir, the same on every node", r.Folder)
	case path.Clean(rel) == "." || rel == "":
		return "it names the role's dir itself: name a folder under it"
	}

	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return fmt.Sprintf("%q has '..': the folder stays under the role's dir", r.Folder)
		}
	}

	for _, g := range r.FolderSkip {
		if err := CheckFolderGlob(g); err != nil {
			return fmt.Sprintf("folder_skip %q: %v (what the folder leaves out is not guessed)", g, err)
		}
	}

	if r.FolderMax != "" {
		n, err := space.ParseSize(r.FolderMax)
		if err != nil || n <= 0 {
			return fmt.Sprintf("folder_max %q: a size above 0, 200M or 1G (how big the shelf may grow is not guessed)", r.FolderMax)
		}
	}

	return ""
}

// CheckFolderGlob says whether g is a folder_skip glob: a path relative to the folder, segments joined by '/', each a
// path.Match pattern or "**" (any number of folders).
func CheckFolderGlob(g string) error {
	switch {
	case strings.TrimSpace(g) == "":
		return fmt.Errorf("empty")
	case strings.HasPrefix(g, "/"):
		return fmt.Errorf("absolute: a glob is relative to the folder")
	}

	for _, seg := range strings.Split(g, "/") {
		if seg == "**" {
			continue
		}

		if seg == "" || seg == ".." {
			return fmt.Errorf("segment %q", seg)
		}

		if _, err := path.Match(seg, ""); err != nil {
			return err
		}
	}

	return nil
}

// folder takes the folder: of each role that may have one, and says, as warnings, what it refused and why. folder_skip or
// folder_max with no folder: mean nothing and are warned of. It reads and writes nothing.
func (c *Crew) folder() []string {
	var warnings []string

	for _, name := range c.roleNames() {
		r := c.Roles[name]
		if r == nil {
			continue
		}

		if strings.TrimSpace(r.Folder) == "" {
			if len(r.FolderSkip) > 0 || r.FolderMax != "" {
				warnings = append(warnings, fmt.Sprintf("role %s: folder_skip and folder_max mean nothing without folder:, ignored", name))
			}

			continue
		}

		if why := c.folderRefusal(r); why != "" {
			warnings = append(warnings, fmt.Sprintf("role %s: folder: is ignored: %s", name, why))

			continue
		}

		f := SeatFolder{Rel: path.Clean(filepath.ToSlash(strings.TrimSpace(r.Folder))), Skip: r.FolderSkip, Max: DefaultFolderMax}
		if r.FolderMax != "" {
			f.Max, _ = space.ParseSize(r.FolderMax)
		}

		if c.folders == nil {
			c.folders = map[string]SeatFolder{}
		}

		c.folders[name] = f
	}

	return warnings
}

// SeatFolders is where a node keeps the sync state of its roles' seat folders: next to the crew file.
func (l Layout) SeatFolders() string { return filepath.Join(l.Dir, "seat-folder") }

// SeatFolderState is the role's seat folder sync state on this node: what it and the space last agreed on, what waits.
func (l Layout) SeatFolderState(role string) string {
	return filepath.Join(l.SeatFolders(), role+".json")
}

// SeatFolderLock is the lock every sync of the role's seat folder on this node holds.
func (l Layout) SeatFolderLock(role string) string {
	return filepath.Join(l.SeatFolders(), role+".lock")
}
