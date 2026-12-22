package cli

// CrewArgs are the flags that aim a printed command at the crew this one was aimed at; none for the default crew.
func (a *App) CrewArgs() string {
	switch {
	case a.CrewFile != "":
		return " --crew " + ShellWord(a.CrewFile)
	case a.Config != "":
		return " --config " + ShellWord(a.Config)
	}

	return ""
}
