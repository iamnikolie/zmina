package flow

// Row is a day of the flow as zmina flow --json prints it: durations in seconds, with how many tasks each was measured on.
type Row struct {
	Date                 string         `json:"date"`
	Landed               int            `json:"landed"`
	WorkN                int            `json:"work_n"`
	WorkMedianS          int64          `json:"work_median_s"`
	WaitN                int            `json:"wait_n"`
	WaitMedianS          int64          `json:"wait_median_s"`
	WaitP90S             int64          `json:"wait_p90_s"`
	RedGates             int            `json:"red_gates"`
	ResultToCloseN       int            `json:"result_to_close_n"`
	ResultToCloseMedianS int64          `json:"result_to_close_median_s"`
	LeadN                int            `json:"lead_n"`
	LeadMedianS          int64          `json:"lead_median_s"`
	LeadP90S             int64          `json:"lead_p90_s"`
	RepeatReviews        []RepeatReview `json:"repeat_reviews,omitempty"`
}
