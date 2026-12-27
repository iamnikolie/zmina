package crew

import (
	"fmt"
	"strings"
)

// CheckerIs reports whether name (a role, one of its copies, or an old name of either) is the crew's checker: the role the crew
// file names under checker:, whose check of a decision a role took itself counts. A crew with no checker has none.
func (c *Crew) CheckerIs(name string) bool {
	if c.Checker == "" || name == "" {
		return false
	}

	role, _, _ := strings.Cut(c.Canonical(name), "#")

	return role == c.Checker
}

// checkChecker says what is wrong with the checker key: a role the crew does not have.
func (c *Crew) checkChecker() error {
	if c.Checker == "" {
		return nil
	}

	if _, ok := c.Roles[c.Checker]; !ok {
		return fmt.Errorf("checker: %q is not one of the roles (%s)", c.Checker, strings.Join(c.Names(), ", "))
	}

	return nil
}
