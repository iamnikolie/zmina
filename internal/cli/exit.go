package cli

// ExitError ends the command with its own exit code (cobra prints the message).
type ExitError struct {
	Code int
	Msg  string
}

func (e *ExitError) Error() string { return e.Msg }
