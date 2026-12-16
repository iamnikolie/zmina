package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

func init() { register(groupOwner, (*app).docCommand) }

func (a *app) docCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "doc",
		Short: "Documents for the owner: versioned Markdown reports, read in the cockpit, printed as a PDF of one revision",
	}

	c.AddCommand(a.docSaveCommand(), a.docLsCommand(), a.docShowCommand(), a.docLogCommand(), a.docDiffCommand(),
		a.docPDFCommand(), a.docSeenCommand())

	return c
}

// docStore is the crew's documents, next to its crew file.
func (a *app) docStore() doc.Store {
	return doc.Store{Dir: crew.Layout{Dir: filepath.Dir(a.CrewPath())}.Docs()}
}

// docSession is the conversation a revision is saved from, when the runtime says it.
func docSession() string {
	for _, k := range []string{"CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}

	return ""
}

// docURL is the document's page on the cockpit, as a path under the address zmina ui serves.
func (a *app) docURL(slug string) string {
	key := "default"

	path := a.CrewPath()
	for _, c := range cli.LocalCrews(a.ExtraCrew()) {
		if c.Path == path {
			key = c.Key
		}
	}

	return "/doc/" + key + "/" + slug
}

func (a *app) docSaveCommand() *cobra.Command {
	var (
		file, base, taskID, note string
		force                    bool
	)

	c := &cobra.Command{
		Use:   "save <name> [--file <md>|-] [--base <rev>]",
		Short: "Save a new revision of a document from Markdown (--base: the revision it was written from)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return errors.New("give the text with --file <path>, or --file - for stdin")
			}

			var raw []byte

			var err error
			if file == "-" {
				raw, err = cli.ReadAllStdin()
			} else {
				raw, err = os.ReadFile(file)
			}

			if err != nil {
				return err
			}

			return a.ReadState(func(s *shift.Shift) error {
				if taskID != "" {
					taskID = task.Normalize(taskID)
				} else {
					taskID = docTaskOf(s)
				}

				r, changed, err := a.docStore().Save(args[0], string(raw), doc.SaveOpts{Base: base, Force: force,
					By: s.By, Session: docSession(), Task: taskID, Note: note, At: s.Now()})
				if err != nil {
					return err
				}

				if !changed {
					fmt.Fprintf(a.Out, "%s r%d %s: unchanged (the text is the latest revision's)\n", r.Doc, r.N, r.Short())

					return nil
				}

				fmt.Fprintf(a.Out, "%s r%d %s · %s\n", r.Doc, r.N, r.Short(), r.Title)
				fmt.Fprintf(a.Out, "read: zmina ui → %s · pdf: zmina doc pdf %s\n", a.docURL(r.Doc), r.Doc)

				return nil
			})
		},
	}

	c.Flags().StringVar(&file, "file", "", "the Markdown (- for stdin)")
	c.Flags().StringVar(&base, "base", "", "the revision the text was written from (number or hash); needed once the document exists")
	c.Flags().BoolVar(&force, "force", false, "save over the latest revision without --base")
	c.Flags().StringVar(&taskID, "task", "", "the task it belongs to (default: the caller's one active task)")
	c.Flags().StringVar(&note, "note", "", "what changed, in a few words")

	return c
}

// docTaskOf is the caller's one active task, when it holds exactly one.
func docTaskOf(s *shift.Shift) string {
	if s.By == "" || s.By == "hand" || s.Tasks == nil {
		return ""
	}

	all, err := s.Tasks.All()
	if err != nil {
		return ""
	}

	found := ""

	for _, t := range all {
		if t.Role == s.By && t.State.Active() {
			if found != "" {
				return ""
			}

			found = t.ID
		}
	}

	return found
}

func (a *app) docLsCommand() *cobra.Command {
	var taskID string

	c := &cobra.Command{
		Use:   "ls",
		Short: "Every document: its latest revision, who saved it, and whether the owner has read it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st := a.docStore()

			docs, err := st.Docs()
			if err != nil {
				return err
			}

			if taskID != "" {
				taskID = task.Normalize(taskID)
			}

			for _, d := range docs {
				if taskID != "" && !docHasTask(st, d.Doc, taskID) {
					continue
				}

				seen, _ := st.Seen(d.Doc)

				read := fmt.Sprintf("read r%d", seen.N)

				switch seen.N {
				case 0:
					read = "unread"
				case d.N:
					read = "read"
				}

				fmt.Fprintf(a.Out, "%-24s r%-3d %s  %-12s %-6s %-9s %s\n", d.Doc, d.N, d.At.Local().Format("01-02 15:04"),
					d.By, d.Task, read, d.Title)
			}

			return nil
		},
	}

	c.Flags().StringVar(&taskID, "task", "", "only the documents with a revision saved under this task")

	return c
}

func docHasTask(st doc.Store, slug, taskID string) bool {
	log, err := st.Log(slug)
	if err != nil {
		return false
	}

	for _, r := range log {
		if r.Task == taskID {
			return true
		}
	}

	return false
}

func (a *app) docShowCommand() *cobra.Command {
	var (
		rev string
		raw bool
	)

	c := &cobra.Command{
		Use:   "show <name> [--rev <rev>] [--raw]",
		Short: "A revision's Markdown (the latest by default), under a line that names it; --raw: the text alone",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.docStore().Get(args[0], rev)
			if err != nil {
				return err
			}

			if !raw {
				line := fmt.Sprintf("%s r%d %s · %s · %s", r.Doc, r.N, r.Short(), r.At.Local().Format(time.DateTime), r.By)
				if r.Task != "" {
					line += " · " + r.Task
				}

				if r.Note != "" {
					line += " · " + r.Note
				}

				fmt.Fprintf(a.Out, "%s\nsave the next one with: zmina doc save %s --base %s --file <md>\n---8<---\n", line,
					r.Doc, r.Short())
			}

			fmt.Fprint(a.Out, r.Body)

			return nil
		},
	}

	c.Flags().StringVar(&rev, "rev", "", "a revision: its number or the start of its hash")
	c.Flags().BoolVar(&raw, "raw", false, "the Markdown alone, as it was saved")

	return c
}

func (a *app) docLogCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "log <name>",
		Short: "Every revision of a document, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st := a.docStore()

			log, err := st.Log(args[0])
			if err != nil {
				return err
			}

			seen, _ := st.Seen(args[0])

			for i := len(log) - 1; i >= 0; i-- {
				r := log[i]

				mark := ""
				if r.N == seen.N {
					mark = "  ← read"
				}

				fmt.Fprintf(a.Out, "r%-3d %s  %s  %-12s %-6s %s%s\n", r.N, r.Short(), r.At.Local().Format("2006-01-02 15:04"),
					r.By, r.Task, r.Note, mark)
			}

			return nil
		},
	}
}

func (a *app) docDiffCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "diff <name> [<from> [<to>]]",
		Short: "What changed between two revisions (default: the one before the latest, and the latest)",
		Args:  cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			st := a.docStore()

			log, err := st.Log(args[0])
			if err != nil {
				return err
			}

			to := log[len(log)-1]
			if len(args) == 3 {
				if to, err = st.Get(args[0], args[2]); err != nil {
					return err
				}
			}

			var from doc.Revision

			if len(args) >= 2 {
				if from, err = st.Get(args[0], args[1]); err != nil {
					return err
				}
			} else if to.N > 1 {
				from = log[to.N-2]
			}

			nameA := "(none)"
			if from.N > 0 {
				nameA = fmt.Sprintf("r%d %s", from.N, from.Short())
			}

			d := crew.UnifiedDiff([]byte(from.Body), []byte(to.Body), nameA, fmt.Sprintf("r%d %s", to.N, to.Short()))
			if d == "" {
				fmt.Fprintln(a.Out, "no difference")

				return nil
			}

			fmt.Fprint(a.Out, d)

			return nil
		},
	}
}

func (a *app) docPDFCommand() *cobra.Command {
	var (
		rev, out, file, previewDir string
		htmlOnly, preview          bool
	)

	c := &cobra.Command{
		Use:   "pdf [<name>] [--rev <rev>] [-o <out.pdf>] [--preview]",
		Short: "Print a revision as a PDF (or --file <md>: a draft not saved); --preview also draws its pages to look at",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				body string
				r    *doc.Revision
				name string
			)

			switch {
			case file != "" && len(args) == 0:
				raw, err := os.ReadFile(file)
				if err != nil {
					return err
				}

				body, name = string(raw), strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))+"-draft"
			case file == "" && len(args) == 1:
				got, err := a.docStore().Get(args[0], rev)
				if err != nil {
					return err
				}

				r, body, name = &got, got.Body, fmt.Sprintf("%s-r%d", got.Doc, got.N)
			default:
				return errors.New("name a document, or give --file <md> for a draft")
			}

			mode := doc.Print
			if htmlOnly {
				mode = doc.Screen
			}

			page, err := doc.HTML(body, doc.Page{Mode: mode, Rev: r})
			if err != nil {
				return err
			}

			if out == "" {
				ext := ".pdf"
				if htmlOnly {
					ext = ".html"
				}

				out = filepath.Join(os.TempDir(), "zmina-doc", name+ext)
			}

			if htmlOnly {
				if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
					return err
				}

				if err := os.WriteFile(out, []byte(page.HTML), 0o600); err != nil {
					return err
				}

				fmt.Fprintln(a.Out, out)

				return nil
			}

			p, err := doc.FindPrinter()
			if err != nil {
				return err
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			if err := p.PrintPDF(ctx, page.HTML, out); err != nil {
				return err
			}

			fmt.Fprintln(a.Out, out)

			if !preview {
				return nil
			}

			dir := previewDir
			if dir == "" {
				dir = strings.TrimSuffix(out, filepath.Ext(out)) + "-pages"
			}

			pv, err := doc.PreviewPDF(ctx, out, dir, 0)
			if err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "%d pages (%s): %s\nsheet: %s\nlook at the sheet and at every page before you send it\n",
				len(pv.Pages), pv.Tool, filepath.Join(dir, "p-*.png"), pv.Sheet)

			return nil
		},
	}

	c.Flags().StringVar(&rev, "rev", "", "a revision: its number or the start of its hash (default: the latest)")
	c.Flags().StringVarP(&out, "out", "o", "", "where to write it (default: the temp dir, zmina-doc/<name>-r<n>.pdf)")
	c.Flags().StringVar(&file, "file", "", "print this Markdown instead of a saved revision (a draft: its footer says so)")
	c.Flags().BoolVar(&htmlOnly, "html", false, "write the page as one HTML file instead (fonts inside)")
	c.Flags().BoolVar(&preview, "preview", false, "also draw each page as a PNG and one sheet of them all")
	c.Flags().StringVar(&previewDir, "preview-dir", "", "where the pictures go (default: next to the PDF)")

	return c
}

func (a *app) docSeenCommand() *cobra.Command {
	var rev string

	c := &cobra.Command{
		Use:   "seen <name> [--rev <rev>]",
		Short: "Mark a revision as read by the owner (the cockpit does it when he opens one)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st := a.docStore()

			r, err := st.Get(args[0], rev)
			if err != nil {
				return err
			}

			if err := st.MarkSeen(r, time.Now()); err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "%s: read up to r%d\n", r.Doc, r.N)

			return nil
		},
	}

	c.Flags().StringVar(&rev, "rev", "", "a revision (default: the latest)")

	return c
}
