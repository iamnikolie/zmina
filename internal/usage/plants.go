package usage

import "time"

// Plant is a planted review (auto_review's plant) decided in the window: the seat that read it, its model, and what became of
// the plant. A void one scores nothing and is left out.
type Plant struct {
	Node    string    `json:"node,omitempty"`
	Crew    string    `json:"crew"`
	Review  string    `json:"review"`
	Seat    string    `json:"seat"`
	Model   string    `json:"model"`
	At      time.Time `json:"at"`
	Outcome string    `json:"outcome"`
}
