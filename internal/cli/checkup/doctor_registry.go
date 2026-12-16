package checkup

import "github.com/iamnikolie/zmina/internal/shift"

// roleOwners maps the pids of the roles that are up to their names, as zmina ls sees them.
func (a *area) roleOwners() map[int]string {
	out := map[int]string{}

	_ = a.ReadState(func(s *shift.Shift) error {
		for _, v := range s.Views() {
			if v.State == shift.PresenceUp && v.PID > 0 {
				out[v.PID] = v.Role
			}
		}

		return nil
	})

	return out
}
