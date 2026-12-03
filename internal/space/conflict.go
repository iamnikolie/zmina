package space

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// A publication made against an older revision lands all the same: home judges it by its base revision, never by a
// clock. A path another node or crew changed since that base is a conflict, and home settles it without losing anyone's
// work:
//
//   - a put onto a path changed since the base, which home holds now with other content, lands as an immutable conflict
//     copy beside it, <name>.conflict-<op_id>; the path keeps what is there;
//   - a put onto a path removed since the base lands at the path: the edit is kept, and the removal is noted;
//   - a rm of a path changed since the base is not done: the edit is kept, and the rm is noted; a path removed since
//     the base on both sides is simply gone;
//   - a mv moves what its author saw (the source's content at the base). A source changed since the base stays where it
//     is, as edited; a target changed since the base takes the moved content as a conflict copy, like a put.
//
// Every conflict is noted in the revision and in the outcome its author gets. The rules are the same on every shelf,
// common/ included.

// What home did with a conflict (Conflict.Kept).
const (
	// KeptCopy: the publication's content went to a conflict copy; the path keeps what home held.
	KeptCopy = "copy"
	// KeptEdit: the publication removed or moved away a path another changed; the change stays, the removal is not done.
	KeptEdit = "edit"
	// KeptPut: the publication put a path another removed; the put lands, the path is back.
	KeptPut = "put"
)

// Conflict is one path a publication touched that another node or crew changed after its base, and what home did.
type Conflict struct {
	// Path is the path the publication touched; Action what it did to it (put, rm, or mv for either end of a move).
	Path   string `json:"path"`
	Action string `json:"action"`
	// Rev is the last revision since the base that changed Path; By who published it, role@node/crew.
	Rev string `json:"rev"`
	By  string `json:"by"`
	// Kept is what home did: KeptCopy (the content is at Copy), KeptEdit or KeptPut.
	Kept string `json:"kept"`
	Copy string `json:"copy,omitempty"`
}

// Describe is the conflict in a sentence for people.
func (c Conflict) Describe() string {
	at := fmt.Sprintf("%s changed at rev %s by %s after this publication's base", c.Path, shortRev(c.Rev), c.By)

	switch c.Kept {
	case KeptCopy:
		return fmt.Sprintf("conflict: %s: %s keeps it, this publication's content is at %s", at, c.Path, c.Copy)
	case KeptEdit:
		return fmt.Sprintf("conflict: %s: the change is kept, this publication's %s of it is not done", at, c.Action)
	case KeptPut:
		return fmt.Sprintf("conflict: %s (removed): this publication puts it back", at)
	}

	return "conflict: " + at
}

// conflictSuffix is what a conflict copy's name ends with: .conflict- and the operation's id.
const conflictSuffix = ".conflict-"

var conflictRe = regexp.MustCompile(`\.conflict-[0-9a-f]{32}$`)

// IsConflictCopy reports whether p names a conflict copy, <name>.conflict-<op_id>. Only home makes one, and none is
// written over: a role may remove one or move it away, never put or move a file onto one.
func IsConflictCopy(p string) bool { return conflictRe.MatchString(strings.ToLower(p)) }

// CheckTarget says whether a role may write a file at p (a put, or the target of a mv): never a conflict copy's name.
func CheckTarget(p string) error {
	if IsConflictCopy(p) {
		return &PathError{Path: p, Why: "a conflict copy's name: home makes those, and none is written over (rm it, or mv it away)"}
	}

	return nil
}

// ConflictCopy is the path of the conflict copy operation id makes of p: <name>.conflict-<id> in the same folder, the
// name cut short when the segment would pass MaxSegment bytes. Each operation's is its own, so repeated conflicts on a
// path, from one node or many, never meet; a name cut short keeps a mark of the whole name (12 hex digits of its
// SHA-256), so two long names that share their start never meet either.
func ConflictCopy(p, id string) string {
	dir, name := "", p
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		dir, name = p[:i+1], p[i+1:]
	}

	suffix := conflictSuffix + id
	if len(name)+len(suffix) > MaxSegment {
		// Cut short, the name keeps a mark of the whole of it: two long names that share their start stay two copies.
		tag := "-" + Sum([]byte(name))[:12]
		name = strings.TrimRight(name[:MaxSegment-len(suffix)-len(tag)], " ") + tag
	}

	return dir + name + suffix
}

// plan is how an operation lands at home: the items that change the tree (a conflict turned into what home does with
// it), the conflicts noted, and the Git objects of content the history already holds that the items put.
type plan struct {
	items     []Item
	conflicts []Conflict
	oids      map[string]string
}

// op is the planned items as an operation of id, for the tree and the budget.
func (p plan) op(id string) Operation { return Operation{V: Version, OpID: id, Items: p.items} }

// resolve plans op over home's head: the paths it touches that another node or crew changed since its base are
// conflicts, settled by the rules above. A base the history does not hold, or a move of a file its base did not hold
// that another changed since, is a refusal: there is nothing home can keep for it.
func (h Home) resolve(ctx context.Context, op Operation, head string, c Caller, manifest map[string]manifestEntry) (plan, error) {
	p := plan{oids: map[string]string{}}

	if op.BaseRev == head {
		p.items = op.Items

		return p, nil
	}

	if op.BaseRev != "" && !h.isAncestor(ctx, op.BaseRev, head) {
		return plan{}, refuse(fmt.Errorf("base revision %s is not in the history of space %s", shortRev(op.BaseRev), h.Org))
	}

	changed, own, err := h.changedSince(ctx, op.BaseRev, head, c)
	if err != nil {
		return plan{}, err
	}

	if len(changed) == 0 {
		p.items = op.Items

		return p, nil
	}

	note := func(path, action string, r Revision, kept, copyPath string) {
		p.conflicts = append(p.conflicts, Conflict{Path: path, Action: action, Rev: r.Rev, By: reportedRole(r.Role) + "@" + r.Node + "/" + r.Crew,
			Kept: kept, Copy: copyPath})
	}

	// put lands it at its path, or as a conflict copy when another changed the path since the base and home holds other
	// content there now.
	put := func(it Item, action string) {
		r, ok := changed[fold(it.Path)]
		if !ok {
			p.items = append(p.items, it)

			return
		}

		cur, now := manifest[it.Path]

		switch {
		case now && cur.SHA256 == it.SHA256:
			p.items = append(p.items, it)
		case now:
			copyPath := ConflictCopy(it.Path, op.OpID)
			note(it.Path, action, r, KeptCopy, copyPath)

			it.Path = copyPath
			p.items = append(p.items, it)
		default:
			note(it.Path, action, r, KeptPut, "")
			p.items = append(p.items, it)
		}
	}

	var base map[string]treeEntry

	for _, it := range op.Items {
		switch it.Action {
		case ActionPut:
			put(it, ActionPut)
		case ActionRm:
			r, ok := changed[fold(it.Path)]
			if !ok {
				p.items = append(p.items, it)

				continue
			}

			if _, now := manifest[it.Path]; now {
				note(it.Path, ActionRm, r, KeptEdit, "")
			}
		case ActionMv:
			from, fromChanged := changed[fold(it.From)]
			_, toChanged := changed[fold(it.Path)]

			if !fromChanged && !toChanged {
				p.items = append(p.items, it)

				continue
			}

			moved := Item{Action: ActionPut, Path: it.Path}

			if fromChanged {
				// What its author moved is the source as it saw it (its base, with its own publications since); the
				// source as another left it stays.
				if base == nil {
					if base, err = h.lsTree(ctx, op.BaseRev); err != nil {
						return plan{}, err
					}
				}

				seen, err := h.seen(ctx, op, it, from, manifest, base, own)
				if err != nil {
					return plan{}, err
				}

				moved.SHA256, moved.Size = seen.SHA256, seen.Size
				p.oids[seen.SHA256] = seen.OID

				if _, now := manifest[it.From]; now {
					note(it.From, ActionMv, from, KeptEdit, "")
				}
			} else {
				e, ok := manifest[it.From]
				if !ok {
					return plan{}, refuse(&PathError{Path: it.From, Why: "not in the space"})
				}

				moved.SHA256, moved.Size = e.SHA256, e.Size
				p.oids[e.SHA256] = e.OID
				p.items = append(p.items, Item{Action: ActionRm, Path: it.From})
			}

			put(moved, ActionMv)
		}
	}

	return p, nil
}

// changedSince is every path a revision after base up to head changed (put, removed, moved away or onto), by its folded
// letters, and the last such revision, but for those c's own node and crew published: its author saw those in its own
// journal when it made the publication.
//
// own are the revisions after base that c's own node and crew published, oldest first.
func (h Home) changedSince(ctx context.Context, base, head string, c Caller) (map[string]Revision, []Revision, error) {
	ids, err := h.revList(ctx, base, head)
	if err != nil {
		return nil, nil, err
	}

	revs, err := h.revisions(ctx, ids)
	if err != nil {
		return nil, nil, err
	}

	changed := map[string]Revision{}

	var own []Revision

	for _, r := range revs {
		if r.Node == c.Node && r.Crew == c.Crew {
			own = append(own, r)

			continue
		}

		for _, it := range r.Items {
			for _, q := range []string{it.Path, it.From} {
				if q != "" {
					changed[fold(q)] = r
				}
			}
		}
	}

	return changed, own, nil
}

// seen is the content the author of op saw at the source of its move it, which another changed since op's base: the
// object that holds it in the history. A move names that content (its SHA-256, as the author's copy and its own
// publications waiting had it); home finds it in the head, at the source in the base, or in the author's own
// publications since the base. A move that names none (a client older than this) is taken as the base's content only
// when none of the author's own publications since the base touched the source; else home cannot tell which version
// its author moved, and refuses rather than move another.
func (h Home) seen(ctx context.Context, op Operation, it Item, from Revision, manifest map[string]manifestEntry, base map[string]treeEntry,
	own []Revision) (manifestEntry, error) {
	conflict := func(why string) error {
		return refuse(fmt.Errorf("conflict: %s changed at rev %s by %s@%s/%s after this publication's base %s, and %s: "+
			"nothing of it lands: refresh, then publish again", it.From, shortRev(from.Rev), reportedRole(from.Role), from.Node, from.Crew,
			shortRev(op.BaseRev), why))
	}

	sumOf := func(oid string) (manifestEntry, error) {
		sums, err := h.sumObjects(ctx, []string{oid})
		if err != nil {
			return manifestEntry{}, err
		}

		return sums[0], nil
	}

	if it.SHA256 == "" {
		for _, r := range own {
			if r.Touches(it.From) {
				return manifestEntry{}, conflict(fmt.Sprintf("its own revision %s changed it too, so home cannot tell which version it moved", shortRev(r.Rev)))
			}
		}

		was, ok := base[it.From]
		if !ok {
			return manifestEntry{}, conflict("its base did not hold it")
		}

		return sumOf(was.oid)
	}

	for _, e := range manifest {
		if e.SHA256 == it.SHA256 {
			return e, nil
		}
	}

	if was, ok := base[it.From]; ok {
		e, err := sumOf(was.oid)
		if err != nil || e.SHA256 == it.SHA256 {
			return e, err
		}
	}

	for i := len(own) - 1; i >= 0; i-- {
		for _, put := range own[i].Items {
			if put.Action != ActionPut || put.SHA256 != it.SHA256 {
				continue
			}

			files, err := h.lsTree(ctx, own[i].Rev)
			if err != nil {
				return manifestEntry{}, err
			}

			if te, ok := files[put.Path]; ok {
				e, err := sumOf(te.oid)
				if err != nil || e.SHA256 == it.SHA256 {
					return e, err
				}
			}
		}
	}

	return manifestEntry{}, conflict(fmt.Sprintf("the content its author moved (sha256 %s) is not in the history", shortRev(it.SHA256)))
}
