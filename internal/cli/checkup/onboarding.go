package checkup

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/onboarding"
	"github.com/iamnikolie/zmina/internal/txt"
)

func init() {
	commands.Add(cli.GroupSetup, build((*area).demoCommand))
	commands.Add(cli.GroupSetup, build((*area).templateCommand))
}

func (a *area) demoCommand() *cobra.Command {
	var keep, asJSON bool
	cmd := &cobra.Command{
		Use: "demo", Short: "Take a sample request through review to a verified local Git merge, offline",
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := onboarding.Demo(cmd.Context(), keep)
			if err != nil {
				return err
			}
			if asJSON {
				return a.PrintJSON(d)
			}
			fmt.Fprintf(a.Out, "Offline demo with scripted roles\n%s  %s\n", d.Work, d.Request)
			fmt.Fprintf(a.Out, "%s  developer changed index.html at %s\n%s  reviewer checked the date, heading and changed files\n", d.Author, d.Head, d.Review)
			fmt.Fprintf(a.Out, "Before merge  %s\nMerged into local main  %s\n", d.Waiting, d.Merge)
			fmt.Fprintf(a.Out, "Verified  %s  SHA-256 %s\n%s  done, local receipt %s\n", d.Artifact, d.SHA256, d.Work, d.Receipt)
			if keep {
				fmt.Fprintf(a.Out, "Kept at %q\nTo look inside run\n  cd %s\n  zmina --crew ./crew.yaml work show %s\n  git -C work show main:index.html\n", d.Directory, txt.QuoteArg(filepath.Join(d.Directory, "crew")), d.Work)
			} else {
				fmt.Fprintln(a.Out, "Temporary crew removed. Run zmina demo --keep to inspect a new delivery.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&keep, "keep", false, "leave the successful temporary crew and repository for inspection")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print delivery evidence as JSON")
	return cmd
}

func (a *area) templateCommand() *cobra.Command {
	var name string
	var asJSON bool
	root := &cobra.Command{Use: "template", Short: "List and create editable local crew templates"}
	list := &cobra.Command{Use: "list", Short: "List editable crew examples", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		scenarios := onboarding.Scenarios()
		if asJSON {
			return a.PrintJSON(scenarios)
		}
		for _, s := range scenarios {
			fmt.Fprintf(a.Out, "%-12s  %s (%s, %s)\n", s.Name, s.Request, s.Roles[0].Name, s.Roles[1].Name)
		}
		return nil
	}}
	list.Flags().BoolVar(&asJSON, "json", false, "include request, criteria and role instructions as JSON")
	create := &cobra.Command{Use: "new <scenario> <new-directory>", Short: "Create a standby crew without starting roles or copying credentials", Args: cobra.ExactArgs(2), RunE: func(_ *cobra.Command, args []string) error {
		c, err := onboarding.Generate(args[0], args[1], name)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "Created %s at %q\nEdit crew.yaml and agents/*/AGENT.md. See README.md for the example request.\nTo see its work run\n  cd %s\n  zmina --crew ./crew.yaml work ls --all\n", c.Name, c.StateDir(), txt.QuoteArg(c.StateDir()))
		return nil
	}}
	create.Flags().StringVar(&name, "name", "", "unique crew name and session prefix (default generated)")
	root.AddCommand(list, create)
	return root
}
