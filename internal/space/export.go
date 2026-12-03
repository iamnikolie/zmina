package space

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// The task export: each node writes the task cards of its crews, whole, to <crew>/tasks/<node>/T-<n>.md, a card the scan
// blocks to T-<n>.unavailable with the rule. It is an operation of its own kind (Operation.Export), journaled and sent as
// any publication is, and home takes it only from that node for that crew, and only under that folder; a role's operation
// never writes a shelf's tasks/ folder. Exported text is data: nothing reads a card back as a task or an instruction.

const (
	// ExportRole is the role an export reports: it is no role's, its node's exporter makes it.
	ExportRole = "export"
	// CardVersion is the format of the front matter of an exported card (its v).
	CardVersion = 1
	// ExportBatch is how many items one export carries at most: a ledger with more cards goes over a few.
	ExportBatch = 500
	// ExportBackoff is how long a node waits after home refused its export before it tries again.
	ExportBackoff = time.Hour

	cardExt        = ".md"
	unavailableExt = ".unavailable"
)

var cardNameRe = regexp.MustCompile(`^(T-[1-9][0-9]*)(\.md|\.unavailable)$`)

// ExportDir is the folder the export of crew on node writes: <crew>/tasks/<node>.
func ExportDir(crew, node string) string { return crew + "/" + Tasks + "/" + node }

// CheckExport says whether the export of crew on node may write p: a card or its unavailable mark straight under
// ExportDir(crew, node), and nothing else, not even another node's export of the same crew. Home checks the same again.
func CheckExport(crew, node, p string) error {
	dir, name := path.Split(p)
	if dir != ExportDir(crew, node)+"/" || !cardNameRe.MatchString(name) {
		return &PathError{Path: p, Why: fmt.Sprintf("the export of crew %s on node %s writes %s/T-<n>%s or T-<n>%s only",
			crew, node, ExportDir(crew, node), cardExt, unavailableExt)}
	}

	return nil
}

// Card is one task card to export: the task's id (T-<n>) and the card below its front matter, as Markdown.
type Card struct {
	ID   string
	Body []byte
}

// Exporter is the export of one crew on one node.
type Exporter struct {
	Crew string
	Node string
}

// front is the front matter of a card or of its unavailable mark: where it comes from (node, crew, task), the format,
// the space's revision the export was made on (the card lands in the next one; space log names it) and when.
func (x Exporter) front(id, rev string, at time.Time) string {
	if rev == "" {
		rev = "none"
	}

	return fmt.Sprintf("---\nv: %d\ntask: %s\nsource_node: %s\ncrew: %s\nspace_rev: %s\nexported_at: %s\n---\n\n",
		CardVersion, id, x.Node, x.Crew, rev, at.UTC().Format(time.RFC3339))
}

// volatile are the keys of the front matter that change with every export and say nothing of the card: a card whose
// other bytes are the same is not exported again.
var volatile = []string{"space_rev: ", "exported_at: "}

// stable is a card without its volatile front matter lines.
func stable(b []byte) []byte {
	lines := bytes.SplitAfter(b, []byte("\n"))
	if len(lines) == 0 || string(lines[0]) != "---\n" {
		return b
	}

	out := make([]byte, 0, len(b))
	out = append(out, lines[0]...)

	inFront := true

	for _, l := range lines[1:] {
		if inFront && string(l) == "---\n" {
			inFront = false
		}

		if inFront && hasAnyPrefix(l, volatile) {
			continue
		}

		out = append(out, l...)
	}

	return out
}

func hasAnyPrefix(b []byte, prefixes []string) bool {
	for _, p := range prefixes {
		if bytes.HasPrefix(b, []byte(p)) {
			return true
		}
	}

	return false
}

// render is what the export writes for c: the card under its front matter, or, when the card is over MaxFile or the scan
// finds something in it, its unavailable mark naming why (the rule and the line, never the value). It returns the file's
// name under ExportDir and its content.
func (x Exporter) render(c Card, rev string, at time.Time) (string, []byte) {
	front := x.front(c.ID, rev, at)
	card := append([]byte(front), c.Body...)

	why := ""

	if n := int64(len(card)); n > MaxFile {
		why = fmt.Sprintf("the card is %s, over the space's file size of %s", FormatSize(n), FormatSize(MaxFile))
	} else if found := Scan(card); len(found) > 0 {
		parts := make([]string, 0, len(found))
		for _, f := range found {
			parts = append(parts, f.String())
		}

		why = "the scan found " + strings.Join(parts, ", ") + " (the rule and the line, never the value)"
	}

	if why == "" {
		return c.ID + cardExt, card
	}

	return c.ID + unavailableExt, []byte(front + fmt.Sprintf("%s of crew %s on node %s is not exported: %s. Ask a role of %s on %s for it.\n",
		c.ID, x.Crew, x.Node, why, x.Crew, x.Node))
}

// Plan is what an export would do.
type Plan struct {
	// Op is the operation that brings the copy to the cards, nil when it holds them already. Blobs are its content.
	Op    *Operation
	Blobs map[string][]byte
	// Unavailable are the cards it marks unavailable, More that the cards needed more than ExportBatch items and the rest
	// waits for the next export.
	Unavailable []string
	More        bool
}

// PlanExport is the export of x as the copy stands: a put for each card the copy does not hold as it is now (the volatile
// lines of the front matter aside), a put of the unavailable mark of each card the scan blocks, and a rm for each card
// or mark of a task that has none now, or the other kind of file. keep are the tasks that did not read now: their cards
// stay as they are. At most ExportBatch items.
func (o Org) PlanExport(x Exporter, cards []Card, keep map[string]bool) (Plan, error) {
	head, err := o.Head()
	if err != nil {
		return Plan{}, err
	}

	files, err := o.Files()
	if err != nil {
		return Plan{}, err
	}

	dir := ExportDir(x.Crew, x.Node) + "/"
	held := map[string]bool{}

	for p := range files {
		if name, ok := strings.CutPrefix(p, dir); ok && cardNameRe.MatchString(name) {
			held[name] = true
		}
	}

	sort.SliceStable(cards, func(i, j int) bool { return cardNum(cards[i].ID) < cardNum(cards[j].ID) })

	at := now()
	plan := Plan{Blobs: map[string][]byte{}}

	var items []Item

	listed := map[string]bool{}

	for _, c := range cards {
		if !cardNameRe.MatchString(c.ID + cardExt) {
			return Plan{}, fmt.Errorf("task id %q: T-<n>", c.ID)
		}

		listed[c.ID] = true

		name, content := x.render(c, head.Rev, at)
		other := c.ID + cardExt

		if name == other {
			other = c.ID + unavailableExt
		} else {
			plan.Unavailable = append(plan.Unavailable, c.ID)
		}

		if !held[name] || !o.holds(dir+name, content) {
			sum := Sum(content)
			plan.Blobs[sum] = content
			items = append(items, Item{Action: ActionPut, Path: dir + name, SHA256: sum, Size: int64(len(content))})
		}

		if held[other] {
			items = append(items, Item{Action: ActionRm, Path: dir + other})
		}
	}

	gone := make([]string, 0)

	for name := range held {
		id := cardNameRe.FindStringSubmatch(name)[1]
		if !listed[id] && !keep[id] {
			gone = append(gone, name)
		}
	}

	sort.Slice(gone, func(i, j int) bool { return cardNum(gone[i]) < cardNum(gone[j]) })

	for _, name := range gone {
		items = append(items, Item{Action: ActionRm, Path: dir + name})
	}

	if len(items) == 0 {
		return plan, nil
	}

	if len(items) > ExportBatch {
		items, plan.More = items[:ExportBatch], true

		kept := map[string][]byte{}

		for _, it := range items {
			if it.Action == ActionPut {
				kept[it.SHA256] = plan.Blobs[it.SHA256]
			}
		}

		plan.Blobs = kept
	}

	plan.Op = &Operation{V: Version, OpID: NewOpID(), Org: o.Name, Export: true, Items: items}

	return plan, nil
}

// holds reports whether the copy's file p is content, its volatile lines aside.
func (o Org) holds(p string, content []byte) bool {
	have, err := os.ReadFile(filepath.Join(o.View(), filepath.FromSlash(p)))

	return err == nil && bytes.Equal(stable(have), stable(content))
}

// cardNum is the number of a task id or a card's file name, T-<n>...; 0 when it has none.
func cardNum(s string) int {
	s = strings.TrimPrefix(s, "T-")

	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		s = s[:end]
	}

	n, _ := strconv.Atoi(s)

	return n
}

// ExportWaits says why the export of x should not be made now, empty when it may: an export of x still waits in the
// journal (one at a time, so the copy it is planned on holds every one before it), or home refused the last one less than
// ExportBackoff ago.
func (o Org) ExportWaits(x Exporter) (string, error) {
	j := o.Journal()

	pending, err := j.List()
	if err != nil {
		return "", err
	}

	for _, e := range pending {
		if x.owns(e) {
			return fmt.Sprintf("export %s waits to land", e.Op.OpID), nil
		}
	}

	rejected, err := j.Rejected()
	if err != nil {
		return "", err
	}

	for _, e := range rejected {
		if x.owns(e) && now().Sub(refusedAt(e)) < ExportBackoff {
			return fmt.Sprintf("home refused export %s: %s; the next is tried an hour after it", e.Op.OpID, e.Rejected), nil
		}
	}

	return "", nil
}

// refusedAt is when home refused e: the time its refusal names, else when it was made.
func refusedAt(e Entry) time.Time {
	if !e.RejectedAt.IsZero() {
		return e.RejectedAt
	}

	return e.Meta.Created
}

func (x Exporter) owns(e Entry) bool {
	return e.Op.Export && e.Meta.Crew == x.Crew && e.Meta.Node == x.Node
}

// Export journals the export plan made, as Publish does a role's publication; the refused exports of x before it leave
// the journal, each said when it was refused, and the new one stands for them.
func (o Org) Export(x Exporter, p Plan, budget int64) (Published, error) {
	if p.Op == nil || !p.Op.Export {
		return Published{}, errors.New("no export to journal")
	}

	rejected, err := o.Journal().Rejected()
	if err != nil {
		return Published{}, err
	}

	for _, e := range rejected {
		if x.owns(e) {
			if err := o.Journal().forget(e); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return Published{}, err
			}
		}
	}

	return o.Publish(Author{Crew: x.Crew, Node: x.Node, Role: ExportRole}, *p.Op, p.Blobs, budget)
}

// exportNote is when the export of a crew on this node was last made, and what stopped it then: the beat makes one at
// most every ExportEvery, and says a failure once.
type exportNote struct {
	V   int       `json:"v"`
	At  time.Time `json:"at"`
	Err string    `json:"err,omitempty"`
}

func (o Org) exportNotePath(x Exporter) string {
	return filepath.Join(o.Dir, "exports", x.Crew+"@"+x.Node+".json")
}

// NoteExport keeps when the export of x was made and what stopped it, nil for nothing.
func (o Org) NoteExport(x Exporter, at time.Time, err error) error {
	n := exportNote{V: 1, At: at.UTC()}
	if err != nil {
		n.Err = err.Error()
	}

	raw, mErr := json.Marshal(n)
	if mErr != nil {
		return mErr
	}

	if err := fsx.MkdirAll(filepath.Dir(o.exportNotePath(x)), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(o.exportNotePath(x), append(raw, '\n'), 0o600)
}

// LastExport is when the export of x was last made and what stopped it then; zero and empty for never.
func (o Org) LastExport(x Exporter) (time.Time, string) {
	raw, err := os.ReadFile(o.exportNotePath(x))
	if err != nil {
		return time.Time{}, ""
	}

	var n exportNote
	if json.Unmarshal(raw, &n) != nil {
		return time.Time{}, ""
	}

	return n.At, n.Err
}
