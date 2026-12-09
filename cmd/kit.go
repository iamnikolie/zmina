package cmd

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// kitCommand is a role's kit: the skills, subagents, rules, hooks, MCP servers and settings the crew file gives it by name.
func (a *app) kitCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "kit",
		Short: "A role's kit: the skills, subagents, rules, hooks and MCP servers the crew file gives it (kit, kit_from, kit_base)",
	}

	c.AddCommand(a.kitShowCommand(), a.kitProbeCommand())

	return c
}

// kitShow is what zmina kit show prints, and its JSON.
type kitShow struct {
	Role    string        `json:"role"`
	Kit     bool          `json:"kit"`
	Place   string        `json:"place,omitempty"`
	Roots   []kit.Root    `json:"roots,omitempty"`
	Entries []kit.Entry   `json:"entries,omitempty"`
	Missing []kit.Missing `json:"missing,omitempty"`
	Dir     string        `json:"dir,omitempty"`
	Flags   []string      `json:"flags,omitempty"`
	Runtime string        `json:"runtime"`
	// Bypasses says the role skips permission prompts: zmina's --settings carries skipDangerousModePermissionPrompt.
	Bypasses bool `json:"bypasses,omitempty"`
	// Applied says whether a start passes the kit: it does, unless a name is in no folder, a hooks, MCP server,
	// settings or Codex agent file is not well formed (Broken), or a Codex or Antigravity role's kit names a kind not
	// applied to it yet (Unbuilt), each of which refuses the start.
	Applied bool `json:"applied"`
	// Unbuilt are the kinds a Codex or Antigravity role's kit names that its start does not apply yet; with any, it is
	// not started.
	Unbuilt []string `json:"unbuilt,omitempty"`
	// Broken says what is wrong with the kit's hooks, MCP server, settings or Codex agent files, or with a Codex role's
	// Codex home (a hooks.json or config.toml that does not read); with it the role is not started.
	Broken string `json:"broken,omitempty"`
	// HooksOff are the keys of the Codex home's own hooks a Codex role's thread switches off.
	HooksOff []string `json:"hooks_off,omitempty"`
}

func (a *app) kitShowCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "show <role>",
		Short: "List what a role's kit resolves to, folder by folder, and the flags its start carries; exit 1 when its start is refused",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.loadCrew()
			if err != nil {
				return err
			}

			base, _, _ := strings.Cut(args[0], "#")

			r, err := c.Role(base)
			if err != nil {
				return err
			}

			v := kitView(c, r, args[0])

			if asJSON {
				if err := a.printJSON(v); err != nil {
					return err
				}
			} else {
				writeKit(a.out, v)
			}

			if len(v.Missing) > 0 {
				return &exitError{code: 1, msg: fmt.Sprintf("zmina kit show: %v", r.KitErr())}
			}

			if v.Broken != "" {
				return &exitError{code: 1, msg: "zmina kit show: role " + r.Name + ": " + v.Broken}
			}

			if len(v.Unbuilt) > 0 {
				return &exitError{code: 1, msg: "zmina kit show: role " + r.Name + ": kit " +
					strings.Join(v.Unbuilt, ", ") + ": not applied to " + runtimeArticle(v.Runtime) + " role by this zmina yet"}
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// kitView is a role's kit as this node resolves it; name is the role or one of its instances.
func kitView(c *crew.Crew, r *crew.Role, name string) kitShow {
	v := kitShow{Role: name, Kit: r.HasKit(), Runtime: roleRuntime(r)}

	if !v.Kit {
		return v
	}

	v.Roots = c.KitRoots()

	if !c.KitHere(r) {
		// Its own place, else the crew's home: a role with no place: is home's; the dispatcher's are its nodes.
		v.Place = c.WhereIs(r)

		return v
	}

	k := r.ResolvedKit()
	v.Entries, v.Missing = k.Entries, k.Missing
	v.Dir = c.Layout().Kit(name)

	switch {
	case r.IsCodex():
		v.Flags = kit.CodexFlags(v.Dir)
	case r.IsAntigravity():
		v.Flags = kit.AntigravityFlags(v.Dir)
	default:
		v.Flags = k.Flags(v.Dir)
		v.Bypasses = r.Bypasses()
	}

	err := k.Check()

	if r.IsCodex() {
		h, herr := (&shift.Shift{Crew: c}).CodexKitHome(r)
		v.HooksOff = h.Hooks
		err = errors.Join(err, herr)
	}

	if err != nil {
		v.Broken = err.Error()
	}

	v.Unbuilt = k.Unbuilt()
	v.Applied = v.Broken == "" && len(v.Unbuilt) == 0 && len(v.Missing) == 0

	return v
}

func writeKit(w io.Writer, v kitShow) {
	if !v.Kit {
		fmt.Fprintf(w, "%s has no kit: it starts with its namespace's own skills, agents, settings and hooks\n", v.Role)

		return
	}

	roots := make([]string, 0, len(v.Roots))
	for _, r := range v.Roots {
		if r.As == r.Dir {
			roots = append(roots, r.As)
		} else {
			roots = append(roots, r.As+" ("+r.Dir+")")
		}
	}

	fmt.Fprintf(w, "%s · kit from %s\n", v.Role, strings.Join(roots, ", "))

	if v.Place != "" {
		fmt.Fprintf(w, "placed on %s: its kit is resolved there (zmina kit show on that node)\n", v.Place)

		return
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	for _, kind := range kit.Kinds {
		var rows []string

		for _, e := range v.Entries {
			if e.Kind != kind {
				continue
			}

			from := e.From
			if len(e.Also) > 0 {
				from += " (also in " + strings.Join(e.Also, ", ") + "; the first wins)"
			}

			rows = append(rows, fmt.Sprintf("  %s\t%s\t%s", e.Name, from, e.Path))
		}

		for _, m := range v.Missing {
			if m.Kind == kind {
				rows = append(rows, fmt.Sprintf("  %s\tmissing\tin no folder of kit_from", m.Name))
			}
		}

		if len(rows) == 0 {
			continue
		}

		fmt.Fprintf(tw, "%s\n", kind)

		for _, row := range rows {
			fmt.Fprintln(tw, row)
		}
	}

	_ = tw.Flush()

	if len(v.Entries)+len(v.Missing) == 0 {
		fmt.Fprintln(w, "(an empty kit: no skills, agents, rules, hooks or MCP servers of its own)")
	}

	fmt.Fprintf(w, "dir: %s\n", v.Dir)

	words := make([]string, 0, len(v.Flags))
	for _, f := range v.Flags {
		words = append(words, shellWord(f))
	}

	fmt.Fprintf(w, "flags: %s\n", strings.Join(words, " "))

	if v.Runtime == "codex" || v.Runtime == "antigravity" {
		if v.Runtime == "codex" {
			fmt.Fprintln(w, "  to its bridge, which lays that thread config over the profile's at each thread start and resume")
		} else {
			fmt.Fprintln(w, "  to its bridge, which appends its rules to the session's system prompt and opens the session with "+
				"its MCP servers, at each start and resume")
		}

		if slices.ContainsFunc(v.Entries, func(e kit.Entry) bool { return e.Kind == kit.Skills }) {
			fmt.Fprintf(w, "skills: linked at each start into %s of the dir it starts in, their paths in the repo's "+
				"info/exclude\n", worktree.AgentSkills)
		}

		if len(v.HooksOff) > 0 {
			fmt.Fprintf(w, "hooks off: %s\n", strings.Join(v.HooksOff, ", "))
		}

		if v.Runtime == "antigravity" && slices.ContainsFunc(v.Entries, func(e kit.Entry) bool { return e.Kind == kit.Hooks }) {
			fmt.Fprintf(w, "hooks: translated into agy's (%s), copied at each start to %s of the dir it starts in, each "+
				"run through zmina's adapter\n", filepath.Join(v.Dir, kit.AntigravityHooksFile), worktree.AgentHooks)
		}

		if v.Runtime == "antigravity" {
			fmt.Fprintln(w, "not switched off: agy's built-in skills and the user's own (~/.gemini/config) stay beside the kit's")
		}
	} else {
		settings := "  and zmina's own --settings"
		if v.Bypasses {
			settings += ", with skipDangerousModePermissionPrompt (the role bypasses permission prompts)"
		}

		if slices.ContainsFunc(v.Entries, func(e kit.Entry) bool { return e.Kind == kit.Settings }) {
			settings += ", the kit's settings under it (zmina's keys win)"
		}

		fmt.Fprintln(w, settings)
	}

	switch {
	case len(v.Unbuilt) > 0:
		fmt.Fprintf(w, "not started: this zmina does not apply kit %s to %s role yet, and refuses to start it "+
			"without them\n", strings.Join(v.Unbuilt, ", "), runtimeArticle(v.Runtime))
	case len(v.Missing) > 0:
		fmt.Fprintln(w, "not started while a name is in no folder of kit_from")
	case v.Broken != "":
		fmt.Fprintf(w, "not started: %s\n", strings.ReplaceAll(v.Broken, "\n", "; "))
	default:
		fmt.Fprintln(w, "applied: each start builds the dir afresh and passes these flags")
	}
}

// roleRuntime is the role's runtime by name: claude, codex or antigravity.
func roleRuntime(r *crew.Role) string {
	switch {
	case r.IsCodex():
		return "codex"
	case r.IsAntigravity():
		return "antigravity"
	}

	return "claude"
}

// runtimeArticle is a runtime as a sentence names it, with its article: "a Codex", "an Antigravity".
func runtimeArticle(runtime string) string {
	switch runtime {
	case "codex":
		return "a Codex"
	case "antigravity":
		return "an Antigravity"
	}

	return "a Claude"
}
