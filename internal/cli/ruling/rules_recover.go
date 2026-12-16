package ruling

// ruleStop is the test's stop of a take at step (ruleFault); nil when no test stops it.
func (a *area) ruleStop(step string) error {
	if a.RuleFault == nil {
		return nil
	}

	return a.RuleFault(step)
}
