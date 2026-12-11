package asks

// CompletionNotice identifies a receipt for delivered work, including older work
// checks written before Quiet existed. A request promoted to a decision still waits.
func (a Ask) CompletionNotice() bool {
	return a.Kind == Check && a.ForOwner() && !a.Decides() && a.Blocks == "" && a.Action == nil &&
		(a.Quiet || a.By == "zmina work" && a.Work != "" && a.Looks())
}
