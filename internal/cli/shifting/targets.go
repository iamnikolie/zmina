package shifting

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/roleproc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// takeLook is the beat's look over crew c (shift.TakeLook), taken before the state lock: the state as it reads without
// the lock, then the crew's tmux server and the registry's sessions of what it runs. nil when there is no crew or tmux
// cannot be asked, and the beat takes one under the lock. A state that does not read gives no marks: every role is
// then read live.
func takeLook(c *crew.Crew) *shift.BeatLook {
	if c == nil {
		return nil
	}

	s := &shift.Shift{Crew: c, Reg: &registry.Registry{Namespace: c.Namespace}}

	if st, err := shift.Read(c.StateDir()); err == nil {
		// As the beat holds it: its roles under their names now (withState).
		st.FoldWas(c.Was())
		s.State = st
	}

	look, err := s.TakeLook(&roleproc.LazyTmux{Socket: c.Socket(), Drop: c.DropEnv, Owner: tmux.OwnerTag(c.Path)})
	if err != nil {
		return nil
	}

	return look
}

// pickRoles resolves the roles a command acts on: the named ones, or with all those matching filter.
func pickRoles(s *shift.Shift, args []string, all bool, filter func(shift.View) bool) ([]string, error) {
	if all {
		var names []string

		for _, v := range s.Views() {
			if filter(v) {
				names = append(names, v.Role)
			}
		}

		return names, nil
	}

	if len(args) == 0 {
		return nil, fmt.Errorf("name roles or pass --all (roles: %s)", strings.Join(s.Crew.Names(), ", "))
	}

	names := make([]string, 0, len(args))

	for _, n := range args {
		if _, err := s.Role(n); err != nil {
			return nil, err
		}

		// A role's old name (was:) is the role.
		names = append(names, s.Crew.Canonical(n))
	}

	return names, nil
}
