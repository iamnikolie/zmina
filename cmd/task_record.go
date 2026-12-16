package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

func (a *app) taskRecordCommand(kind string) *cobra.Command {
	var file, revision, handoff string
	var asJSON, full bool
	c := &cobra.Command{Use: kind + " <id>", Short: "Read or save a role-shaped worker " + kind, Args: cobra.ExactArgs(1), Example: recordExample(kind), RunE: func(cmd *cobra.Command, args []string) error {
		if file != "" {
			return a.saveRecordFile(args[0], kind, file, handoff, cmd)
		}
		return a.readState(func(s *shift.Shift) error {
			t, err := s.Tasks.Get(args[0])
			if err != nil {
				return err
			}
			ref := t.Result
			if kind == "checkpoint" {
				ref = t.Checkpoint
			}
			rev := revision
			if rev == "" {
				if ref == nil {
					return fmt.Errorf("no %s recorded", kind)
				}
				rev = ref.Revision
			}
			src, rev, err := resolveRecord(s, t, kind, rev)
			if err != nil {
				return err
			}
			if kind == "checkpoint" {
				noteFetched(s, t)
			}
			if asJSON {
				d, err := record.Load(s.Crew.StateDir(), kind, src, rev)
				if err != nil {
					return err
				}
				return a.printJSON(d)
			}
			view := recordCompact
			if full {
				view = recordFull
			}
			return a.printRecord(s, t, kind, src, rev, view)
		})
	}}
	c.Flags().StringVar(&file, "file", "", "JSON file mapping role section names to strings; - reads stdin")
	c.Flags().StringVar(&revision, "revision", "", "read a specific immutable revision")
	c.Flags().BoolVar(&asJSON, "json", false, "read JSON with shape, content and provenance")
	c.Flags().BoolVar(&full, "full", false, "every section whole (default: the summary whole, the rest clipped to a line)")
	handoffFlag(c, &handoff)
	return c
}

// recordExample is the help example of task result and task checkpoint: the JSON to save, one string for each section of
// the role's handoff shape. The sections are the crew's own, so the example names the ones a crew file with no handoff:
// gets (crew.HandoffFor, the lessons section left out as recordShape does), and says where the role's own are shown.
func recordExample(kind string) string {
	var (
		c crew.Crew
		r crew.Role
	)

	parts := make([]string, 0, 8)

	for _, sec := range recordShape(c.HandoffFor(&r)).Sections {
		parts = append(parts, fmt.Sprintf("%q:%q", sec.Name, "..."))
	}

	file := "zmina task " + kind + " T-1 --file " + kind + ".json"
	show := "zmina task " + kind + " T-1 --full"
	width := max(len(file), len(show)) + 2

	return "  # one string for each section of your crew's handoff shape (zmina task handoff T-1 --json shows it); by default:\n" +
		"  echo '{" + strings.Join(parts, ",") + "}' | zmina task " + kind + " T-1 --file -\n" +
		fmt.Sprintf("  %-*s # the same JSON from a file\n", width, file) +
		fmt.Sprintf("  %-*s # read the saved one", width, show)
}

// noteFetched tells an open rotation of the task's role that the role read the task's note: run by the role itself, named by
// its own ZMINA_ROLE. A command that does not say who runs it (a tool of an agent's session with no ZMINA_ROLE, the owner's
// shell) is not evidence of the role having read it: unlike a doorbell's fetch, which a caller that does not say is taken for
// the role's, this is a claim about one role's reading. Noted in the role's rotation record with no lock, and never a
// failure of the read.
func noteFetched(s *shift.Shift, t task.Task) {
	if s.By != t.Role {
		return
	}

	_ = shift.RecordRotationEvidence(s.Crew.Layout(), t.Role, shift.EvidenceNoteFetched, t.ID, t.Role, callerSession(s, t.Role), s.Now())
}

// saveRecordFile saves a record from a file, and makes it the task's result or checkpoint: unless the session that saves it
// is not the one the task is handed to now (ledger.Current), whose record is kept as a revision and changes nothing of the task.
// readSmallFile reads a file, or stdin for -, of at most 1 MiB.
func readSmallFile(file string, cmd *cobra.Command) ([]byte, error) {
	in := cmd.InOrStdin()
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("record exceeds 1 MiB")
	}
	return raw, nil
}

func (a *app) saveRecordFile(id, kind, file, handoff string, cmd *cobra.Command) error {
	raw, err := readSmallFile(file, cmd)
	if err != nil {
		return err
	}
	var values map[string]string
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	// What zmina checks of the text asks git and the file system: it is asked before the lock, of the task as it stands now, so
	// that no other crew command waits on git; under the lock it is taken while the task names the same place, criteria and shape.
	pre := a.premark(id, kind, values)
	return a.withState(func(s *shift.Shift) error {
		t, err := s.Tasks.Get(id)
		if err != nil {
			return err
		}
		// A dropped task's work was called off: no result is saved for it (nor a review made) until it is reopened.
		if kind == "result" {
			if err := ledger.RefuseDropped(t, "no result is saved for it"); err != nil {
				return err
			}
		}
		r, err := s.Role(t.Role)
		if err != nil {
			return err
		}
		t, standing, err := a.hold(s, t, handoff, true)
		if err != nil {
			return err
		}
		// A lessons section is filed as lessons and leaves the record: its place is the lessons store, and a
		// lesson the scan refuses must not stay in the record either.
		var lessonErr error
		if _, ok := values["lessons"]; ok {
			lessonErr = lesson.FromCheckpoint(s, values, t.Role, t.ID)
			delete(values, "lessons")
		}
		if lessonErr != nil {
			fmt.Fprintln(a.Err, "zmina: lessons not filed:", lessonErr)
		}
		d := record.Document{Version: 1, Kind: kind, Task: t.ID, Role: t.Role, By: s.By, At: s.Now(), Shape: recordShape(s.Crew.HandoffFor(r)), Values: values}
		ref, err := record.Save(s.Crew.StateDir(), d)
		if err != nil {
			return err
		}
		if standing.Late {
			return a.lateReport(s, t, kind, ref.Revision, standing)
		}
		ref.Gen = standing.Gen
		// What zmina can check of the text it checks now, and keeps with the reference: the same text saved again after a
		// commit it names is marked anew.
		if pre != nil && pre.basis == marksBasis(t, d.Shape) {
			ref.Marks = pre.marks
		} else {
			ref.Marks = judgeRecord(t, d)
		}
		previous := t.Result
		// A checkpoint records the task's working brief the role wrote beside it, and says when it is over its cap.
		briefNew := false
		if kind == "checkpoint" {
			previous = t.Checkpoint
			var warning string
			if briefNew, warning = s.RecordBrief(&t); warning != "" {
				fmt.Fprintln(a.Err, "zmina:", warning)
			}
			// The same text saved again with the brief it asked for is the note a restart waits for: saved now, not when
			// the text first was (record.Save keeps the first time).
			if briefNew {
				ref.At = d.At
			}
		}
		// Resubmitting a result on a new hand-out keeps its file and original time.
		// The task's reference records which hand-out supplied it for this close.
		sameResult := kind == "result" && previous != nil && previous.Revision == ref.Revision
		if previous == nil || previous.Revision != ref.Revision || !slices.Equal(previous.Marks, ref.Marks) || briefNew ||
			(sameResult && previous.Gen != ref.Gen) ||
			(kind == "checkpoint" && (!t.CheckpointTaskUpdated.Equal(t.Updated) || t.HandoffIncomplete)) {
			if kind == "result" {
				t.Result = &ref
			} else {
				t.Checkpoint = &ref
				t.HandoffIncomplete = false
				t.CheckpointTaskUpdated = d.At
			}
			// RecordLate suppresses the notice only for a revision that was not
			// already the task's result. Keep an existing notice on resubmission.
			if t.TakeLate(kind, ref.Revision) && kind == "result" && !sameResult {
				delete(s.State.RecordNotified, "result/"+t.ID+"/"+ref.Revision)
			}
			t.Updated = d.At
			if err := s.Tasks.Put(t); err != nil {
				return err
			}
			s.Log(t.Role, kind, t.ID, ref.Revision+" (worker-reported)")
		}
		s.NotifyRecords()
		// The notice goes now when the dispatcher can take it, not at the next beat.
		s.Deliver()
		fmt.Fprintf(a.Out, "%s %s %s\n", t.ID, kind, ref.Revision)
		return nil
	})
}

// Record views: the whole record, the first section whole and the others clipped, or one line.
const (
	recordFull = iota
	recordCompact
	recordLine
)

func (a *app) printTaskRecord(s *shift.Shift, t task.Task, kind, revision string, view int) error {
	return a.printRecord(s, t, kind, recordTask(t, kind, revision), revision, view)
}

// printRecord prints revision of the record kept under task src (t's own id, or the task it was carried from).
func (a *app) printRecord(s *shift.Shift, t task.Task, kind, src, revision string, view int) error {
	d, err := record.Load(s.Crew.StateDir(), kind, src, revision)
	if err != nil {
		return err
	}
	if view == recordLine {
		line := fmt.Sprintf("%s: %s · %s", kind, revision[:min(12, len(revision))], d.At.Local().Format("2006-01-02 15:04"))
		if d.Task != t.ID {
			line += " · from " + d.Task
		}
		if g := recordGist(d); g != "" {
			line += " · " + txt.Clip(oneLine(g), 200)
		}
		fmt.Fprintln(a.Out, line)
		printMarks(a.Out, t, kind, revision, false)
		return nil
	}
	fmt.Fprintf(a.Out, "%s: %s · %s · worker-reported\n", kind, revision, d.At.Local().Format("2006-01-02 15:04:05"))
	printMarks(a.Out, t, kind, revision, view == recordFull)
	if d.Task != t.ID {
		fmt.Fprintf(a.Out, "source task: %s\n", d.Task)
	}
	clipped := false
	for i, section := range d.Shape.Sections {
		v := d.Values[section.Name]
		if view == recordFull || i == gistIndex(d) {
			fmt.Fprintf(a.Out, "%s:\n%s\n", section.Name, v)
			continue
		}
		short := txt.Clip(oneLine(v), 240)
		clipped = clipped || short != v
		fmt.Fprintf(a.Out, "%s: %s\n", section.Name, short)
	}
	if clipped {
		// The hint opens this revision of this crew's record, not whatever is latest by the time it is run.
		fmt.Fprintf(a.Out, "full: zmina --crew %s task %s %s --revision %s --full\n",
			txt.QuoteArg(s.Crew.Path), kind, t.ID, record.Short(record.Revisions(s.Crew.StateDir(), kind, t.RecordSources(kind)), revision))
	}
	return nil
}

// gistIndex is the section that says the gist: summary when the shape has it, else the first.
func gistIndex(d record.Document) int {
	for i, section := range d.Shape.Sections {
		if section.Name == "summary" {
			return i
		}
	}
	return 0
}

func recordGist(d record.Document) string {
	if len(d.Shape.Sections) == 0 {
		return ""
	}
	return d.Values[d.Shape.Sections[gistIndex(d)].Name]
}

// oneLine folds every run of whitespace, newlines too, into one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// resolveRecord is the task whose records hold rev (t itself, or the task its current record was carried from) and
// rev whole: --revision takes a hash's start as well as the hash, as long as one record in all those places has it.
func resolveRecord(s *shift.Shift, t task.Task, kind, rev string) (string, string, error) {
	return record.Find(s.Crew.StateDir(), kind, t.RecordSources(kind), rev)
}

func recordTask(t task.Task, kind, revision string) string {
	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}
	if ref != nil && ref.Revision == revision && ref.Task != "" {
		return ref.Task
	}
	return t.ID
}

// recordShape is the shape a record is held to: the role's handoff shape without its lessons section. A shape names
// that section to ask the role for lessons; what it writes there is filed as lessons and leaves the record, so the
// record has no such section to carry, and a role with nothing learned may leave it out.
func recordShape(shape crew.HandoffShape) crew.HandoffShape {
	out := crew.HandoffShape{Sections: make([]crew.Section, 0, len(shape.Sections))}

	for _, sec := range shape.Sections {
		if sec.Name != "lessons" {
			out.Sections = append(out.Sections, sec)
		}
	}

	return out
}
