package mesh

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"time"
)

// CrewHealth is how one crew of a node stands, as the node tells its peers in its signed hello. Ages are seconds on
// the telling node's clock, so a skewed clock does not change them.
type CrewHealth struct {
	Crew string `json:"crew"`
	// TickAge is how long ago its ticker last beat; negative when it never did.
	TickAge int64 `json:"tick_age"`
	// Stopped is how long its shift has been stopped; 0 while it is not.
	Stopped int64 `json:"stopped,omitempty"`
	Retired bool  `json:"retired,omitempty"`
	// MovedTo is the crew the owner says it went on as (zmina retire --moved-to).
	MovedTo string `json:"moved_to,omitempty"`
	// Sum is the hash of the crew file as this node holds it, told only for a crew whose file declares nodes: (one file
	// for every node, so two nodes that tell different sums hold different files). Held are the roles of it up on this
	// node, the dispatcher and copies apart. Both are fields a zmina from before them never reads or tells.
	Sum  string   `json:"sum,omitempty"`
	Held []string `json:"held,omitempty"`
	// Roam are the holder records of the crew's roaming roles as this node keeps them (roam: true), told only for a crew
	// that has one: a peer of the crew adopts a record with a higher epoch than its own.
	Roam []RoamHolder `json:"roam,omitempty"`
}

// RoamHolder is one roaming role's holder record as a node tells it: the node that holds the role, the record's epoch
// (higher is later) and the id of the hop that made it.
type RoamHolder struct {
	Role   string `json:"role"`
	Holder string `json:"holder"`
	Epoch  int64  `json:"epoch"`
	Hop    string `json:"hop,omitempty"`
}

// plainHop is what a hop id told by a peer may be.
var plainHop = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// Plain reports a record that holds nothing but plain words: a role's name, a node's, an epoch from 0 and a plain hop id.
func (h RoamHolder) Plain() bool {
	return plainRole.MatchString(h.Role) && plainNode.MatchString(h.Holder) && h.Epoch >= 0 && (h.Hop == "" || plainHop.MatchString(h.Hop))
}

// plainRoam keeps the records of a told list that are plain, one a role, heldMax at most.
func plainRoam(in []RoamHolder) []RoamHolder {
	var out []RoamHolder

	for _, h := range in {
		if len(out) == heldMax {
			break
		}

		if h.Plain() && !slices.ContainsFunc(out, func(o RoamHolder) bool { return o.Role == h.Role }) {
			out = append(out, h)
		}
	}

	return out
}

// tickerGone is how long a ticker may be silent before a crew counts as not running: past a slow beat or two.
const tickerGone = 5 * time.Minute

// Running reports a crew whose dispatcher will get a line: its ticker beats, its shift is not stopped or retired.
func (h CrewHealth) Running() bool {
	return !h.Retired && h.Stopped == 0 && h.TickAge >= 0 && time.Duration(h.TickAge)*time.Second <= tickerGone
}

// SilentAfter is how long a crew's ticker may go without a beat before the owner is warned: twice tickerGone, so one slow
// beat or a machine that slept a few minutes is not a warning.
const SilentAfter = 10 * time.Minute

// Silent is how long the crew's ticker has gone without a beat as of now, as a node told it at at: the age it told and the
// time since, a node that cannot be reached telling nothing newer. Zero when that is not over SilentAfter, the crew is stopped
// or retired (nobody wants it to beat), or its ticker never beat (a crew not set up yet).
func (h CrewHealth) Silent(at, now time.Time) time.Duration {
	if h.Retired || h.Stopped > 0 || h.TickAge < 0 {
		return 0
	}

	d := time.Duration(h.TickAge) * time.Second
	if !at.IsZero() && now.After(at) {
		d += now.Sub(at)
	}

	if d <= SilentAfter {
		return 0
	}

	return d
}

// SilentWords is a silence in words: "no ticker beat for 2h".
func SilentWords(d time.Duration) string {
	return "no ticker beat for " + spanWords(int64(d/time.Second))
}

// Why says in words why it is not running; "running" when it is.
func (h CrewHealth) Why() string {
	switch {
	case h.Retired && h.MovedTo != "":
		return "retired, moved to " + h.MovedTo
	case h.Retired:
		return "retired"
	case h.Stopped > 0:
		return "stopped " + spanWords(h.Stopped) + " ago"
	case h.TickAge < 0:
		return "its ticker never beat"
	case !h.Running():
		return "no ticker beat for " + spanWords(h.TickAge)
	}

	return "running"
}

func spanWords(seconds int64) string {
	d := time.Duration(seconds) * time.Second

	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}

	return fmt.Sprintf("%dm", int(d.Minutes()))
}

// crewsMax is how many crews of one node are told or kept, and heldMax how many held roles of one crew.
const (
	crewsMax = 64
	heldMax  = 64
)

// crewData is this node's crews as they go in a hello.
func (n *Node) crewData() []byte {
	if n.Health == nil {
		return nil
	}

	crews := n.Health()
	if len(crews) > crewsMax {
		crews = crews[:crewsMax]
	}

	data, err := json.Marshal(crews)
	if err != nil {
		return nil
	}

	return data
}

// crewsMessage is what a node signs over its crews' health. It signs the bytes it sends, so a field a newer zmina
// adds still verifies here.
func crewsMessage(side string, nonce, crews []byte) []byte {
	return []byte(fmt.Sprintf("zmina-crews-v1\x00%s\x00%x\x00%s", side, nonce, crews))
}

// plainCrew and plainAddress are what a crew name and a moved_to told by a peer may be: such words reach a
// dispatcher's boot line and a sender's terminal, so they carry nothing but a name.
var (
	plainCrew    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	plainRole    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	plainSum     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	plainNode    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	plainAddress = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}/[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// readCrewHealth reads what a peer signed: nil when it does not read, a crew with no plain name left out.
func readCrewHealth(data []byte) []CrewHealth {
	if len(data) == 0 {
		return nil
	}

	var in []CrewHealth
	if err := json.Unmarshal(data, &in); err != nil {
		return nil
	}

	out := make([]CrewHealth, 0, len(in))

	for _, h := range in {
		if len(out) == crewsMax {
			break
		}

		if !plainCrew.MatchString(h.Crew) {
			continue
		}

		if !plainAddress.MatchString(h.MovedTo) {
			h.MovedTo = ""
		}

		if !plainSum.MatchString(h.Sum) {
			h.Sum = ""
		}

		h.Held = plainRoles(h.Held)
		h.Roam = plainRoam(h.Roam)

		out = append(out, h)
	}

	return out
}

// plainRoles keeps the role names of a told list that are plain words, each once, heldMax at most; a role name goes into a
// dispatcher's note.
func plainRoles(in []string) []string {
	var out []string

	for _, r := range in {
		if len(out) == heldMax {
			break
		}

		if plainRole.MatchString(r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}

	return out
}
