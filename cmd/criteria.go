package cmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/shift"
)

// criteriaCommand is the owner's criteria for kinds of work read by meaning: he writes them, a checker will hold a draft to
// them, a verdict will name the version and its sum.
func (a *app) criteriaCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "criteria",
		Short: "The owner's criteria for a kind of work read by meaning: set a new version (his hand only), list them, show one",
	}

	c.AddCommand(a.criteriaSetCommand(), a.criteriaLsCommand(), a.criteriaShowCommand())

	return c
}

func (a *app) criteriaStore(s *shift.Shift) criteria.Store {
	return criteria.Store{Dir: s.Crew.Layout().Criteria()}
}

func (a *app) criteriaSetCommand() *cobra.Command {
	var file string

	c := &cobra.Command{
		Use:   "set <kind> --file <md>|-",
		Short: "Write a kind's criteria as its next version, from a file or stdin (the owner's hand; a role is refused)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := args[0]
			if err := criteria.CheckKind(kind); err != nil {
				return err
			}

			if file == "" {
				return errors.New("give the criteria with --file <path>, or --file - for stdin")
			}

			return a.readState(func(s *shift.Shift) error {
				// What a checker holds work to is the owner's word: a role that wrote it would judge its own case.
				if err := a.ownerHandIn(s, "zmina criteria set"); err != nil {
					return err
				}

				var (
					text []byte
					err  error
				)

				if file == "-" {
					text, err = readAllStdin()
				} else {
					text, err = os.ReadFile(file)
				}

				if err != nil {
					return err
				}

				v, changed, err := a.criteriaStore(s).Set(kind, text)
				if err != nil {
					return err
				}

				if !changed {
					fmt.Fprintf(a.out, "criteria %s v%d %s: unchanged (the text is the latest version's)\n", v.Kind, v.N, v.Short())

					return nil
				}

				s.Log("", "criteria-set", "", fmt.Sprintf("%s v%d %s", v.Kind, v.N, v.Short()))
				fmt.Fprintf(a.out, "criteria %s v%d %s · %d bytes\n", v.Kind, v.N, v.Short(), len(v.Text))

				return nil
			})
		},
	}

	c.Flags().StringVar(&file, "file", "", "the criteria, Markdown (- for stdin)")

	return c
}

func (a *app) criteriaLsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List the kinds with criteria: the latest version, its sum and age, how many versions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				st := a.criteriaStore(s)

				kinds, err := st.Kinds()
				if err != nil {
					return err
				}

				if len(kinds) == 0 {
					fmt.Fprintln(a.out, "no criteria (the owner writes a kind's with zmina criteria set <kind> --file <md>)")

					return nil
				}

				for _, k := range kinds {
					vs, err := st.Versions(k)
					if err != nil {
						return err
					}

					v := vs[len(vs)-1]
					fmt.Fprintf(a.out, "%s  v%d  %s  %s  %s\n", k, v.N, v.Short(), age(max(s.Now().Sub(v.At), 0)), versionsWord(len(vs)))
				}

				return nil
			})
		},
	}
}

func versionsWord(n int) string {
	if n == 1 {
		return "1 version"
	}

	return fmt.Sprintf("%d versions", n)
}

func (a *app) criteriaShowCommand() *cobra.Command {
	var version int

	c := &cobra.Command{
		Use:   "show <kind> [--version <n>]",
		Short: "Print a kind's criteria: the latest version, or --version n",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				st := a.criteriaStore(s)

				var (
					v   criteria.Version
					err error
				)

				if version > 0 {
					v, err = st.Get(args[0], version)
				} else {
					v, err = st.Latest(args[0])
				}

				if errors.Is(err, criteria.ErrNone) {
					return fmt.Errorf("%s has no criteria (the owner writes them with zmina criteria set %s --file <md>)", args[0], args[0])
				}

				if err != nil {
					return err
				}

				fmt.Fprintf(a.out, "criteria %s v%d %s · written %s ago\n\n", v.Kind, v.N, v.Sum, age(max(s.Now().Sub(v.At), 0)))
				fmt.Fprint(a.out, string(v.Text))

				if !strings.HasSuffix(string(v.Text), "\n") {
					fmt.Fprintln(a.out)
				}

				return nil
			})
		},
	}

	c.Flags().IntVar(&version, "version", 0, "the version to print (default: the latest)")

	return c
}
