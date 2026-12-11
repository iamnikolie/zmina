package crew

// Temporary roles: a role made for a short purpose (watch something for three days) that never goes to git. It lives in
// crew.d/temp-roles.yaml beside the crew file, in the crew file's own schema (roles:), on the node it was made on and on no
// other: it is never written to the crew file, never committed, never pushed. Every load merges it into the crew (loadWith),
// so it works like any role; a load that reads the crew file alone (LoadFile: an edit's check, a push, the file's source)
// never sees it. Each one carries expires and budget; past expires the ticker releases it and removes it from the store,
// keeping a tombstone (crew.d/temp-roles.gone.json) so its spend is still counted. zmina seat promote makes one permanent.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// TempRoles is this node's store of temporary roles (crew.d/temp-roles.yaml): the crew file's schema, roles: only.
func (l Layout) TempRoles() string { return filepath.Join(l.Dir, "crew.d", "temp-roles.yaml") }

// TempGone is the tombstones of the temporary roles removed from the store (crew.d/temp-roles.gone.json): the sessions
// whose spend is still the crew's.
func (l Layout) TempGone() string { return filepath.Join(l.Dir, "crew.d", "temp-roles.gone.json") }

// tempFile is how a warning names the store.
const tempFile = "crew.d/temp-roles.yaml"

// TempWarning starts every warning a load gives of the temporary roles.
const TempWarning = tempFile

// TempMaxLife is the longest a temporary role lives: its expires is at most this far from when it is set.
const TempMaxLife = 30 * 24 * time.Hour

// Temp reports a temporary role: one of this node's crew.d/temp-roles.yaml, not of the crew file.
func (r *Role) Temp() bool { return r != nil && r.temp }

// TempExpired reports a temporary role past its expires.
func (r *Role) TempExpired(now time.Time) bool {
	return r.Temp() && !r.expiresAt.IsZero() && !now.Before(r.expiresAt)
}

// mergeTemp is the second pass of a load: the crew file again, with the store's temporary roles merged in. c is the first
// pass, the file alone; it is what comes back, with a warning, when the store does not read or the merge does not load.
func (c *Crew) mergeTemp(raw []byte, o loadOpts, node func() (string, string)) (*Crew, error) {
	// written is when the store was last written: no expires is further than TempMaxLife past it, whoever wrote the file. A store about
	// to be written (the check of a temp edit) is written now.
	tempRaw, written := o.temp, time.Now()
	if tempRaw == nil {
		path := c.Layout().TempRoles()

		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return c, nil
		}

		if err != nil {
			return c.tempTrouble(o, err.Error())
		}

		if fi, err := os.Stat(path); err == nil {
			written = fi.ModTime()
		}

		tempRaw = b
	}

	entries, problems, err := c.tempEntries(tempRaw, o.tempStrict, written)
	if err != nil {
		return c.tempTrouble(o, err.Error())
	}

	if o.tempStrict && len(problems) > 0 {
		return nil, fmt.Errorf("%s: %s", tempFile, problems[0])
	}

	for _, p := range problems {
		c.Warnings = append(c.Warnings, tempFile+" "+p)
	}

	if len(entries) == 0 {
		return c, nil
	}

	// Should the merge not load, every entry is left out: each is still ended at its deadline (TempLeftOut).
	left := c.tempLeft
	for name, r := range entries {
		c.tempLeft = append(c.tempLeft, c.leftOut(name, r, written))
	}

	merged, err := build(c.Path, raw, o.strict, node, entries)
	if err != nil {
		return c.tempTrouble(o, "the crew does not load with them: "+strings.TrimPrefix(err.Error(), "crew: "+c.Path+": "))
	}

	merged.Warnings, merged.tempLeft = c.Warnings, left

	return merged, nil
}

// tempTrouble is a store that cannot be merged: an error for the check of a temp edit, else the crew file alone and a warning.
func (c *Crew) tempTrouble(o loadOpts, why string) (*Crew, error) {
	if o.tempStrict {
		return nil, fmt.Errorf("%s: %s", tempFile, why)
	}

	c.Warnings = append(c.Warnings, tempFile+": "+why+"; its temporary roles are left out")

	return c, nil
}

// tempEntries reads the store against the crew file alone (c): the entries that may be merged, and what is wrong with the rest,
// one line an entry. A store that does not read is an error. A role the crew file has too is the file's: the entry is left
// out, said only outside a strict check (it is what a promote cut short leaves, and the next beat drops it).
// An entry left out for what it is (not for a name the file has, nor on a machine that is no node) is kept in c.tempLeft, so that
// the beat still ends it at its deadline.
func (c *Crew) tempEntries(raw []byte, strict bool, written time.Time) (map[string]*Role, []string, error) {
	tc, warnings, err := decode(raw)
	if err != nil {
		return nil, nil, err
	}

	problems := slices.Clone(warnings)

	if len(tc.Roles) > 0 && c.Spread() && !c.Runs() {
		return nil, append(problems, "this machine is no node of the crew, so its temporary roles run nowhere and are left out"), nil
	}

	names := make([]string, 0, len(tc.Roles))
	for n := range tc.Roles {
		names = append(names, n)
	}

	sort.Strings(names)

	out := map[string]*Role{}

	for _, name := range names {
		r := tc.Roles[name]

		if c.Roles[name] != nil {
			if !strict {
				problems = append(problems, fmt.Sprintf("role %s is in the crew file too, which wins; the temporary entry is dropped at the next beat", name))
			}

			continue
		}

		if why := c.tempProblem(name, r, written); why != "" {
			problems = append(problems, fmt.Sprintf("role %s: %s, left out", name, why))
			c.tempLeft = append(c.tempLeft, c.leftOut(name, r, written))

			continue
		}

		out[name] = r
	}

	return out, problems, nil
}

// TempLeft is an entry of the store that the load left out for what it is (no expires or budget, a lead that is gone, an expires
// past the limit, a merge that does not load): it runs as no role, and the beat removes it once its Deadline passes, with a
// tombstone of its Session.
type TempLeft struct {
	Role, Session, Expires string
	// Deadline is its expires, never later than TempMaxLife past the store's last write (and that, for an expires that does not read).
	Deadline time.Time
}

// TempLeftOut is the store's entries the load left out for what they are (TempLeft).
func (c *Crew) TempLeftOut() []TempLeft { return c.tempLeft }

func (c *Crew) leftOut(name string, r *Role, written time.Time) TempLeft {
	l := TempLeft{Role: name, Session: c.Prefix + name, Deadline: written.Add(TempMaxLife)}

	if r != nil {
		l.Expires = r.Expires
		if r.Session != "" {
			l.Session = r.Session
		}

		if at, err := ParseTime(r.Expires); err == nil && at.Before(l.Deadline) {
			l.Deadline = at
		}
	}

	return l
}

// TempNow reads what the store and the crew file say of a temporary role now, for a step that acts on it under the state lock
// (the crew the caller holds was read before it): its expires as the store has it ("" when the store has it no more), and whether
// the crew file has the role (a promote, perhaps one cut short).
func TempNow(crewPath, name string) (expires string, inFile bool, err error) {
	te, err := OpenTemp(crewPath)
	if err != nil {
		return "", false, err
	}

	if !te.Has(name) {
		return "", false, nil
	}

	fe, err := Open(crewPath)
	if err != nil {
		return "", false, err
	}

	return te.TempExpires(name), fe.Has(name), nil
}

// TempUnder names the store's entries whose lead: is the role: a role of the crew file one of them works under.
func TempUnder(crewPath, lead string) []string {
	raw, err := os.ReadFile(Layout{Dir: filepath.Dir(crewPath)}.TempRoles())
	if err != nil {
		return nil
	}

	tc, _, err := decode(raw)
	if err != nil {
		return nil
	}

	var out []string

	for name, r := range tc.Roles {
		if r != nil && r.Lead == lead {
			out = append(out, name)
		}
	}

	sort.Strings(out)

	return out
}

// tempProblem says why an entry of the store cannot be a temporary role of this crew, "" when it can.
func (c *Crew) tempProblem(name string, r *Role, written time.Time) string {
	switch {
	case !roleRe.MatchString(name):
		return "names are lowercase words joined by dashes"
	case r == nil || r.Expires == "" || r.Budget <= 0:
		return "a temporary role needs expires and budget"
	case len(r.Place) > 0:
		return "place: a temporary role runs only on the node it was made on"
	case len(r.Was) > 0 || r.Instances != 0:
		return "was and instances are not for a temporary role"
	case c.Watches[name] != nil:
		return "a watch of the crew file has that name"
	case c.was[name] != "":
		return "an old name (was:) of role " + c.was[name]
	case r.Lead != "" && (c.Roles[r.Lead] == nil || r.Lead == name):
		return "lead: " + r.Lead + " is no role of the crew file"
	}

	at, err := ParseTime(r.Expires)
	if err != nil {
		return "expires: " + err.Error()
	}

	// The limit holds whoever wrote the file, a role's session included: a rewrite buys at most TempMaxLife from its own write.
	if at.Sub(written) > TempMaxLife+time.Minute {
		return fmt.Sprintf("expires %s is more than 30 days after the store was written (%s)", r.Expires, written.Format("2006-01-02 15:04"))
	}

	for _, o := range c.Owner {
		if strings.TrimPrefix(strings.TrimSpace(o), "@") == name {
			return "a name of the owner (owner:)"
		}
	}

	return ""
}

// OpenTemp opens this node's store of temporary roles for editing, beside the crew file at crewPath: an empty one when there is
// none. Its Save writes the store alone, after the crew has loaded with it; nothing goes to the crew file, its history or git.
func OpenTemp(crewPath string) (*Edit, error) {
	path := Layout{Dir: filepath.Dir(crewPath)}.TempRoles()

	e := &Edit{path: path, temp: true, crewPath: crewPath}

	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		raw = nil
	case err != nil:
		return nil, fmt.Errorf("crew: %w", err)
	default:
		e.sum = sumOf(raw)
	}

	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, &e.doc); err != nil {
			return nil, fmt.Errorf("crew: %s: %w", path, err)
		}
	}

	if e.doc.Kind == 0 {
		e.doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}

	if e.doc.Kind != yaml.DocumentNode || len(e.doc.Content) == 0 || e.doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("crew: %s is not a mapping", path)
	}

	return e, nil
}

// Temp reports an edit of the temporary roles' store (OpenTemp), not of the crew file.
func (e *Edit) Temp() bool { return e.temp }

// Has reports whether the edited file has the role.
func (e *Edit) Has(name string) bool { return lookup(e.roles(false), name) != nil }

// saveTemp writes the store after the crew has loaded with it, every entry merged: a store the load would leave an entry of out
// is not written. It replaces the store OpenTemp read and no other (ErrChangedMeanwhile).
func (e *Edit) saveTemp() error {
	raw, err := e.bytes()
	if err != nil {
		return err
	}

	if _, err := loadWith(e.crewPath, loadOpts{strict: true, node: thisNode, temp: raw, tempStrict: true}); err != nil {
		return fmt.Errorf("not saved, the crew would not load: %w", err)
	}

	return e.writeTemp(raw)
}

// writeTemp puts raw in place of the store, when the store is still the one OpenTemp read.
func (e *Edit) writeTemp(raw []byte) error {
	cur, err := os.ReadFile(e.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("crew: %w", err)
	}

	if now := sumIfAny(cur, err); now != e.sum {
		return ErrChangedMeanwhile
	}

	if err := fsx.MkdirAll(filepath.Dir(e.path), 0o700); err != nil {
		return fmt.Errorf("crew: %w", err)
	}

	if err := fsx.WriteFile(e.path, raw, 0o600); err != nil {
		return fmt.Errorf("crew: %w", err)
	}

	e.sum = sumOf(raw)

	return nil
}

func sumIfAny(raw []byte, err error) string {
	if err != nil {
		return ""
	}

	return sumOf(raw)
}

func (e *Edit) bytes() ([]byte, error) {
	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)

	if err := enc.Encode(&e.doc); err != nil {
		return nil, fmt.Errorf("crew: %w", err)
	}

	return buf.Bytes(), nil
}

// TempExpires is the expires the store says for the role, "" when the store has no such role.
func (e *Edit) TempExpires(name string) string {
	body := lookup(e.roles(false), name)
	if body == nil {
		return ""
	}

	if v := lookup(body, "expires"); v != nil {
		return v.Value
	}

	return ""
}

// RemoveTempIf drops the temporary role from the store when its expires is still the one the caller read (a seat set that moved it
// meanwhile keeps it), and keeps its tombstone first. The caller holds the state lock, which every writer of the store holds: the
// store is read again here, under it. removed is false when the role is not there or its expires moved.
func RemoveTempIf(crewPath, name, expires string, gone Gone) (removed bool, err error) {
	e, err := OpenTemp(crewPath)
	if err != nil {
		return false, err
	}

	if !e.Has(name) || e.TempExpires(name) != expires {
		return false, nil
	}

	return true, e.removeTemp(name, &gone)
}

// RemoveTemp drops the role from the store whatever its expires, keeping its tombstone first when gone is not nil. removed is false
// when the store has no such role.
func RemoveTemp(crewPath, name string, gone *Gone) (removed bool, err error) {
	e, err := OpenTemp(crewPath)
	if err != nil {
		return false, err
	}

	if !e.Has(name) {
		return false, nil
	}

	return true, e.removeTemp(name, gone)
}

// removeTemp drops the role and writes the store, the tombstone first: a removal cut short leaves a tombstone of a role still
// there, which counts nothing twice, never a role gone with its spend.
func (e *Edit) removeTemp(name string, gone *Gone) error {
	if gone != nil {
		if err := AddGone(e.crewPath, *gone); err != nil {
			return err
		}
	}

	if err := e.Remove(name); err != nil {
		return err
	}

	raw, err := e.bytes()
	if err != nil {
		return err
	}

	return e.writeTemp(raw)
}

// PruneTemp drops from the store the roles the crew file has too (fileHas): the file wins, and the entry is what a promote cut
// short between its two writes leaves. The caller holds the state lock. It returns the names dropped.
func PruneTemp(crewPath string, fileHas func(string) bool) ([]string, error) {
	e, err := OpenTemp(crewPath)
	if err != nil {
		return nil, err
	}

	roles := e.roles(false)
	if roles == nil {
		return nil, nil
	}

	var dropped []string

	for i := 0; i+1 < len(roles.Content); i += 2 {
		if fileHas(roles.Content[i].Value) {
			dropped = append(dropped, roles.Content[i].Value)
		}
	}

	if len(dropped) == 0 {
		return nil, nil
	}

	for _, name := range dropped {
		_ = e.Remove(name)
	}

	raw, err := e.bytes()
	if err != nil {
		return nil, err
	}

	return dropped, e.writeTemp(raw)
}

// AddTempRole copies the role's entry from the store (from) into the crew file's edit as a permanent role: every key but expires,
// and place: the node given, when one is (the node it ran on, on a crew over nodes whose home is another). It refuses a role the
// file has.
func (e *Edit) AddTempRole(from *Edit, name, place string) error {
	if e.temp || !from.temp {
		return errors.New("crew: a temporary role is copied from the store into the crew file")
	}

	src := lookup(from.roles(false), name)
	if src == nil {
		return fmt.Errorf("no temporary role %q", name)
	}

	roles := e.roles(true)
	if lookup(roles, name) != nil {
		return fmt.Errorf("role %s is already in the crew file", name)
	}

	body := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}

	if src.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(src.Content); i += 2 {
			if k := src.Content[i].Value; k == "expires" || k == "place" {
				continue
			}

			body.Content = append(body.Content, src.Content[i], src.Content[i+1])
		}
	}

	if place != "" {
		body.Content = append(body.Content, scalar("place"), scalar(place))
	}

	roles.Content = append(roles.Content, scalar(name), body)

	return nil
}

// Gone is the tombstone of a temporary role the store no longer holds: its session, so that its spend is still the crew's.
type Gone struct {
	Role    string    `json:"role"`
	Session string    `json:"session"`
	Expires string    `json:"expires,omitempty"`
	Removed time.Time `json:"removed"`
}

// goneKeep is how long a tombstone is kept: past it, the role's sessions are older than any spend read asks about.
const goneKeep = 400 * 24 * time.Hour

// AddGone keeps a tombstone: one a session, the newest kept; those past goneKeep go. The caller holds the state lock.
func AddGone(crewPath string, g Gone) error {
	path := Layout{Dir: filepath.Dir(crewPath)}.TempGone()
	all := readGone(path)

	if g.Removed.IsZero() {
		g.Removed = time.Now()
	}

	all = slices.DeleteFunc(all, func(o Gone) bool {
		return o.Session == g.Session || g.Removed.Sub(o.Removed) > goneKeep
	})
	all = append(all, g)

	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("crew: %w", err)
	}

	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("crew: %w", err)
	}

	if err := fsx.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("crew: %w", err)
	}

	return nil
}

// GoneTemp is the tombstones of the crew's removed temporary roles, oldest first; none when the file is not there or does not read.
func (c *Crew) GoneTemp() []Gone { return readGone(c.Layout().TempGone()) }

func readGone(path string) []Gone {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var all []Gone
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}

	return all
}
