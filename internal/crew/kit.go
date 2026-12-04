package crew

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/kit"
)

// checkKits validates kit_from, kit_base and every role's kit as the file states them; it reads no folder.
func (c *Crew) checkKits() error {
	seen := map[string]bool{}

	for _, f := range c.KitFrom {
		f = strings.TrimSpace(f)

		switch {
		case f == "":
			return errors.New("kit_from: an empty folder")
		case seen[f]:
			return fmt.Errorf("kit_from: %s is listed twice", f)
		}

		seen[f] = true
	}

	if c.KitBase != nil {
		if err := c.KitBase.Check("kit_base"); err != nil {
			return err
		}
	}

	for _, name := range c.Names() {
		r := c.Roles[name]
		if r.Kit == nil {
			continue
		}

		if err := r.Kit.Check("kit"); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}

		if len(c.KitFrom) == 0 {
			return fmt.Errorf("role %s: kit: kit_from names no folder to take it from", name)
		}
	}

	return nil
}

// resolveKitRoots are kit_from's folders, made absolute; the word namespace is the crew's namespace. A folder in the
// crew's kits/, where zmina builds each role's kit, is refused: a build would write into what it reads.
func (c *Crew) resolveKitRoots() ([]kit.Root, error) {
	home := filepath.Dir(c.Path)
	built := c.Layout().Kits()

	var roots []kit.Root

	for _, f := range c.KitFrom {
		f = strings.TrimSpace(f)
		if f == kit.Namespace {
			roots = append(roots, kit.Root{As: f, Dir: c.Namespace, Namespace: true})

			continue
		}

		dir := anchor(home, ExpandHome(f))
		if rel, err := filepath.Rel(built, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("kit_from %s: %s is where zmina builds the roles' kits; take them from another folder", f, built)
		}

		roots = append(roots, kit.Root{As: f, Dir: dir})
	}

	return roots, nil
}

// resolveKit looks the role's kit up in kit_from. A name no folder holds marks the role (KitErr), and with strict is
// refused, as a gone dir is; a role placed on another node is that node's to resolve.
func (c *Crew) resolveKit(r *Role, strict bool) error {
	r.kit, r.kitErr = kit.Kit{}, nil
	if r.Kit == nil || c.placedElsewhere(r) {
		return nil
	}

	r.kit = kit.Resolve(c.kitRoots, c.KitNames(r))
	if err := r.kit.Err(c.kitRoots); err != nil {
		r.kitErr = fmt.Errorf("role %s: %w", r.Name, err)
		if strict {
			return r.kitErr
		}
	}

	return nil
}

// KitRoots are kit_from's folders, resolved.
func (c *Crew) KitRoots() []kit.Root { return c.kitRoots }

// KitNames are the names a role with a kit gets: kit_base's, then its own. Empty for a role with none.
func (c *Crew) KitNames(r *Role) kit.Names {
	if r.Kit == nil {
		return kit.Names{}
	}

	var base kit.Names
	if c.KitBase != nil {
		base = *c.KitBase
	}

	return kit.Merge(base, *r.Kit)
}

// HasKit says whether the role has a kit (a kit: key, even an empty one).
func (r *Role) HasKit() bool { return r.Kit != nil }

// ResolvedKit is the role's kit as found in kit_from at load; empty for a role with none or placed on another node.
func (r *Role) ResolvedKit() kit.Kit { return r.kit }

// KitErr names a kit entry no folder of kit_from holds, nil when every one is found. The crew still loads with it, as
// with a gone dir; the crew check of an edit (LoadStrict) refuses it.
func (r *Role) KitErr() error { return r.kitErr }

// KitHere says whether this node resolves the role's kit: it has one and is not placed on another node.
func (c *Crew) KitHere(r *Role) bool { return r.Kit != nil && !c.placedElsewhere(r) }
