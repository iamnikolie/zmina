package cli

// DoctorCheck is one line of the doctor's report.
type DoctorCheck struct {
	Name   string `json:"name"`
	Level  string `json:"level"` // ok, warn, fail
	Detail string `json:"detail"`
}
