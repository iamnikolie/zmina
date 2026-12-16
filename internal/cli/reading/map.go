package reading

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/lean"
)

func init() { commands.Add(cli.GroupPlumbing, build((*area).mapCommand)) }

// mapCommand is zmina map: what a repository already has, folder by folder, small enough to read before the first
// grep. Needs no crew file.
func (a *area) mapCommand() *cobra.Command {
	var max string

	c := &cobra.Command{
		Use:   "map [folder]",
		Short: "Map a repository: each folder with the names its source files export, in about 2k characters",
		Long: `Map what a repository already has, under a cap (default 2k characters): one line a folder, the names its
source files export (Go exported funcs and types, TypeScript and JavaScript exports, Rust pub items, Python top-level
defs and classes; C#, Java and PHP top-level names), tests, fixtures and generated files left out. Shared folders
(lib, util, api, internal...) first; the folders past the cap are counted. In a git work tree the files are git's
(ignored ones left out); elsewhere a walk that skips node_modules, vendor, dist, build and hidden folders. The folder
defaults to the current one.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := chars(max)
			if err != nil {
				return err
			}

			if n == 0 {
				n = 2000
			}

			cwd, _ := os.Getwd()

			dir := cwd
			if len(args) == 1 {
				dir = absPath(args[0], cwd)
			}

			text, err := lean.Map(dir, n)
			if err != nil {
				return err
			}

			fmt.Fprint(a.Out, text)

			a.meter(func(r *lean.Record) {
				r.Kind, r.Out, r.Path = "map", len(text), dir
			})

			return nil
		},
	}

	c.Flags().StringVar(&max, "max", "", "the cap in characters (2k by default; 8k, 8000)")

	return c
}
