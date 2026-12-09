package asks

// Snapshot is what zmina read when a typed ask about a branch was made, so that the rule judges the branch as it was filed
// and not as the ledger reads later: the tasks landed into the branch, its reviews within base..head, the landings into it
// still under way and the repository holding base and head. Names are kept as they were then. A snapshot with nothing in it
// is written as none.
type Snapshot struct {
	Landed   []LandedTask   `json:"landed,omitempty"`
	Reviews  []BranchReview `json:"reviews,omitempty"`
	Landings []Landing      `json:"landings,omitempty"`
	Repo     string         `json:"repo,omitempty"`
}

// IsZero reports whether the snapshot holds nothing; a nil one holds nothing too.
func (s *Snapshot) IsZero() bool {
	return s == nil || len(s.Landed) == 0 && len(s.Reviews) == 0 && len(s.Landings) == 0 && s.Repo == ""
}

// LandedTask is one task landed into the branch: its id and state, the seat it was given to and the seat that closed it
// ("" for the owner or zmina), the commit its landing set the branch to and the one the branch had before, whether it had criteria and a check of its own and
// who set each, and the seat of every decided item still open on it. CriteriaSum and CheckSum are digests of the criteria's text
// and of the check's spec as they stood (never empty, none too has one: an item filed before they were kept has neither), and
// CheckSetBy is who set the check as it stood, apart from CheckBy, which is the setter of the check that ran at the close.
type LandedTask struct {
	Task        string   `json:"task"`
	Status      string   `json:"status,omitempty"`
	Seat        string   `json:"seat,omitempty"`
	Closer      string   `json:"closer,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	Prev        string   `json:"prev,omitempty"`
	Criteria    bool     `json:"criteria,omitempty"`
	CriteriaBy  string   `json:"criteria_by,omitempty"`
	Check       bool     `json:"check,omitempty"`
	CheckBy     string   `json:"check_by,omitempty"`
	CriteriaSum string   `json:"criteria_sum,omitempty"`
	CheckSum    string   `json:"check_sum,omitempty"`
	CheckSetBy  string   `json:"check_set_by,omitempty"`
	OpenDecided []string `json:"open_decided,omitempty"`
	// Repo is the repository the task names when it is not the snapshot's ("" for that one, or none named).
	Repo string `json:"repo,omitempty"`
}

// BranchReview is one review of the branch at a head within base..head: its task, the head and round it reviewed, the seat
// it was given to and the one that closed it, whether that close was bound to its hand-out, and whether it passes.
type BranchReview struct {
	Task   string `json:"task"`
	Head   string `json:"head,omitempty"`
	Round  int    `json:"round,omitempty"`
	Seat   string `json:"seat,omitempty"`
	Closer string `json:"closer,omitempty"`
	Bound  bool   `json:"bound,omitempty"`
	Passes bool   `json:"passes,omitempty"`
}

// Landing is a task's landing into the branch that was under way, not recorded: the task and the commit it was to set.
type Landing struct {
	Task   string `json:"task"`
	Commit string `json:"commit,omitempty"`
}
