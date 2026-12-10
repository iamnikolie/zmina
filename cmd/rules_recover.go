package cmd

// ruleStop is the test's stop of a take at step (ruleFault); nil when no test stops it.
func (a *app) ruleStop(step string) error {
	if a.ruleFault == nil {
		return nil
	}

	return a.ruleFault(step)
}
