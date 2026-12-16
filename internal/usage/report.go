package usage

import (
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/registry"
)

// Report is what zmina usage --json prints.
type Report struct {
	By      string     `json:"by"`
	Since   time.Time  `json:"since"`
	Rows    []cost.Row `json:"rows"`
	Total   cost.Row   `json:"total"`
	Prices  string     `json:"prices"`
	Missing []string   `json:"missing,omitempty"`
	// Restarts are the roles' restarts for their context in the window (restart_at, restart_idle).
	Restarts []Restart `json:"restarts,omitempty"`
	// Lessons are the lessons triage runs in the window and their cost.
	Lessons []Lesson `json:"lessons,omitempty"`
	// ReviewFindings are the rejects of the window whose findings auto_review's verify checked, or could not.
	ReviewFindings []Review `json:"review_findings,omitempty"`
	// Asks are each role's questions to the owner in the last 7 days against its ask_budget, whatever the window.
	Asks []Ask `json:"asks,omitempty"`
	// Plants are the planted reviews of the window that were scored (auto_review's plant).
	Plants []Plant `json:"plants,omitempty"`
	// Fills are what the tools put into the roles' context, by tool kind, with --by tool.
	Fills []registry.Fill `json:"fills,omitempty"`
	// WallHours is the time any of the counted roles was at work; SessionHours their sessions' time together.
	WallHours    float64 `json:"wall_hours"`
	SessionHours float64 `json:"session_hours"`
}

// PeerCells is what a peer answers zmina usage --cells with.
type PeerCells struct {
	Cells    []cost.Cell `json:"cells"`
	Problems []string    `json:"problems,omitempty"`
	Restarts []Restart   `json:"restarts,omitempty"`
	Lessons  []Lesson    `json:"lessons,omitempty"`
	Fills    []Fill      `json:"fills,omitempty"`
	// ReviewFindings are absent from a peer older than them.
	ReviewFindings []Review `json:"review_findings,omitempty"`
	// Plants are absent from a peer older than them.
	Plants []Plant `json:"plants,omitempty"`
	// Stretches are absent from a peer older than them: its hours are not in the wall-clock time.
	Stretches []Stretch `json:"stretches,omitempty"`
	// Asks are absent from a peer older than them.
	Asks []Ask `json:"asks,omitempty"`
}
