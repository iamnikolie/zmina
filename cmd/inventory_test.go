package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

// inventoryGolden is every command the tree holds, as commandInventory writes it.
var inventoryGolden = func() string {
	path, _ := filepath.Abs(filepath.Join("testdata", "commands.golden"))

	return path
}()

// The command tree is the contract the crews, hooks and the owner type against: every path, alias, help group, hidden
// or deprecated mark, flag, shorthand, type and default. A change that moves code between packages leaves it as it is;
// a change that means to alter it records the new one with go test ./cmd -run TestCommandInventory -update.
func TestCommandInventory(t *testing.T) {
	got := commandInventory(NewRoot(io.Discard, io.Discard))

	if *updateGolden {
		require.NoError(t, os.WriteFile(inventoryGolden, []byte(got), 0o644))

		return
	}

	want, err := os.ReadFile(inventoryGolden)
	require.NoError(t, err, "record it with -update")
	require.Equal(t, string(want), got, "the command tree changed: if on purpose, record it with -update")
}

// machineDefaults are flag defaults the machine sets (its CPU count): the inventory writes them as <machine>.
var machineDefaults = map[string]bool{"zmina sys sim whatif --parallel": true}

// commandInventory is one block a command, sorted by path: the command's line, then a line a flag it declares.
func commandInventory(root *cobra.Command) string {
	var blocks []string

	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		blocks = append(blocks, commandBlock(c))

		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)

	sort.Strings(blocks)

	return strings.Join(blocks, "")
}

func commandBlock(c *cobra.Command) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s", c.CommandPath())

	if len(c.Aliases) > 0 {
		fmt.Fprintf(&b, " aliases=%s", strings.Join(c.Aliases, ","))
	}

	if c.GroupID != "" {
		fmt.Fprintf(&b, " group=%s", c.GroupID)
	}

	if c.Hidden {
		b.WriteString(" hidden")
	}

	if c.Deprecated != "" {
		fmt.Fprintf(&b, " deprecated=%q", c.Deprecated)
	}

	if c.Runnable() {
		b.WriteString(" runs")
	}

	b.WriteString("\n")

	for _, set := range []struct {
		kind  string
		flags *pflag.FlagSet
	}{{"flag", c.LocalNonPersistentFlags()}, {"persistent", c.PersistentFlags()}} {
		set.flags.VisitAll(func(f *pflag.Flag) {
			fmt.Fprintf(&b, "  %s --%s", set.kind, f.Name)

			if f.Shorthand != "" {
				fmt.Fprintf(&b, " -%s", f.Shorthand)
			}

			def := f.DefValue
			if machineDefaults[c.CommandPath()+" --"+f.Name] {
				def = "<machine>"
			}

			fmt.Fprintf(&b, " %s=%q", f.Value.Type(), def)

			if f.NoOptDefVal != "" {
				fmt.Fprintf(&b, " bare=%q", f.NoOptDefVal)
			}

			if f.Hidden {
				b.WriteString(" hidden")
			}

			if f.Deprecated != "" {
				fmt.Fprintf(&b, " deprecated=%q", f.Deprecated)
			}

			b.WriteString("\n")
		})
	}

	return b.String()
}
