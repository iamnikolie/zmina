package worktree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// AgentHooks is where agy finds a dir's own hooks file, below the dir its session runs in: an Antigravity role's kit
// hooks, translated into agy's format, are copied there.
const AgentHooks = ".agents/hooks.json"

// Hooked is what PlaceHooks did in a dir.
type Hooked struct {
	// Written says the file was written, Removed that zmina's file was taken away.
	Written, Removed bool
	// Exclude is the info/exclude file whose block holds the file's line; empty when none was added to.
	Exclude string
}

// PlaceHooks makes dir/.agents/hooks.json the hooks file content, which names one hook, name (zmina's prefix before
// the role's kit dir): a copy, as agy does not read that file through a link. A file there whose only hook is name is
// that role's own of an earlier start, and is replaced (with content nil, removed); a file holding anything else is
// the dir's own, or another role's, and is never touched: content for it is an error naming it, as agy reads one hooks
// file per workspace, and a role never runs without its kit's hooks. Its path goes first into zmina's block of the
// repo's info/exclude, as LinkSkills's links do. A dir whose .agents is not a folder of its own is refused, as
// LinkSkills refuses it; with content nil it is left as it is.
func PlaceHooks(dir, name, prefix string, content []byte) (Hooked, error) {
	var h Hooked

	if err := CheckSkillsFolder(dir); err != nil {
		if content == nil {
			return h, nil
		}

		return h, err
	}

	path := filepath.Join(dir, AgentHooks)

	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if content == nil {
			return h, nil
		}
	case err != nil:
		return h, fmt.Errorf("%s: %w", path, err)
	default:
		owner := hooksOwner(raw, prefix)
		if owner != name {
			if content == nil {
				return h, nil
			}

			if owner != "" {
				return h, fmt.Errorf("%s holds the kit hooks of %s, another role in this dir: agy reads one hooks "+
					"file per dir", path, strings.TrimPrefix(owner, prefix))
			}

			return h, fmt.Errorf("%s is the dir's own hooks file: agy reads one hooks file per dir, so a kit's "+
				"hooks cannot go beside it", path)
		}

		if content == nil {
			if err := os.Remove(path); err != nil {
				return h, fmt.Errorf("%s: %w", path, err)
			}

			h.Removed = true

			return h, nil
		}

		if bytes.Equal(raw, content) {
			return h, nil
		}
	}

	if h.Exclude, err = excludeAt(dir, []string{AgentHooks}); err != nil {
		return h, err
	}

	if err := os.Mkdir(filepath.Dir(path), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return h, err
	}

	// Made since the first look, a link there would carry the file out of dir.
	if err := CheckSkillsFolder(dir); err != nil {
		return h, err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".hooks.zmina-")
	if err != nil {
		return h, err
	}

	if _, err := tmp.Write(content); err != nil {
		return h, errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}

	if err := tmp.Close(); err != nil {
		return h, errors.Join(err, os.Remove(tmp.Name()))
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		return h, errors.Join(err, os.Remove(tmp.Name()))
	}

	h.Written = true

	return h, nil
}

// hooksOwner is the name of the one hook a hooks file holds when that name begins with prefix (zmina's file); empty for
// any other file.
func hooksOwner(raw []byte, prefix string) string {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) != 1 {
		return ""
	}

	name := slices.Collect(maps.Keys(obj))[0]
	if !strings.HasPrefix(name, prefix) {
		return ""
	}

	return name
}
