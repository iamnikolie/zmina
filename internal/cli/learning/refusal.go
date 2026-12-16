package learning

import "errors"

// quietRefusal is a reason a run does not go: an error by hand, nothing for the ticker.
func quietRefusal(scheduled bool, why string) error {
	if scheduled {
		return nil
	}

	return errors.New(why)
}
