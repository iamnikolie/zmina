package space

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// MaxFile is the largest file the space takes: its decoded size, the bytes published.
	MaxFile = 20 << 20
	// DefaultBudget is a space's budget when its declaration sets no space_max.
	DefaultBudget = 2 << 30
	// ReservePercent is the share of the budget kept for the space's metadata: content fills the rest.
	ReservePercent = 5
	// NoticePercent is how full the space is when the member dispatchers are told, once.
	NoticePercent = 80
)

// Usage is what the space takes on a node, its one accounting: live content (the files of the copy), the history (kept
// here on the space's home, else as home last said), staging (writes a crash left half done, what a refresh read so far,
// and on home the uploads it waits for, each whole from the moment home asked for it), the journal (publications
// waiting to land, and refused ones) and pinned content (files lines name, kept as they were at their revisions, each
// content once and whole from the moment it is kept, also while it is the same file as one of the copy's: Shared is how
// much of Pinned is, and so counted in Live too).
type Usage struct {
	Live    int64 `json:"live"`
	History int64 `json:"history"`
	Staging int64 `json:"staging"`
	Journal int64 `json:"journal"`
	Pinned  int64 `json:"pinned,omitempty"`
	Shared  int64 `json:"shared,omitempty"`
}

// Total is everything the usage counts (Shared is part of Pinned, not added again).
func (u Usage) Total() int64 { return u.Live + u.History + u.Staging + u.Journal + u.Pinned }

// Usable is the part of budget content may fill: the rest is kept for metadata.
func Usable(budget int64) int64 { return budget - budget*ReservePercent/100 }

// Percent is how full the usable part of budget is, rounded down.
func (u Usage) Percent(budget int64) int {
	usable := Usable(budget)
	if usable <= 0 {
		return 100
	}

	return int(u.Total() * 100 / usable)
}

// QuotaError is a publication refused because the space would pass its budget.
type QuotaError struct {
	Org          string
	Have, Add    int64
	Usable, Full int64
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("space %s is full for this: it holds %s of %s usable (budget %s, %d%% kept for metadata), and this adds %s; "+
		"history and the files kept for lines are never pruned, so nothing is published until the owner raises space_max", e.Org,
		FormatSize(e.Have), FormatSize(e.Usable), FormatSize(e.Full), ReservePercent, FormatSize(e.Add))
}

// Fits says whether add more bytes fit in the space of org with budget, refused with a QuotaError when the total
// would pass the usable part.
func (u Usage) Fits(org string, budget, add int64) error {
	if u.Total()+add > Usable(budget) {
		return &QuotaError{Org: org, Have: u.Total(), Add: add, Usable: Usable(budget), Full: budget}
	}

	return nil
}

// StagingError is a publication refused because the room its upload needs is not there: the space and the uploads
// already waiting at home take it.
type StagingError struct {
	Org             string
	Have, Add, Room int64
	Waiting         int64
}

func (e *StagingError) Error() string {
	return fmt.Sprintf("space %s has no room to take this publication's content: it holds %s of %s (%s of it uploads waiting at home), "+
		"and this one uploads %s; publish it again once those have landed, or the owner raises space_max", e.Org,
		FormatSize(e.Have), FormatSize(e.Room), FormatSize(e.Waiting), FormatSize(e.Add))
}

// Stages says whether a publication waiting for its content may hold add bytes of staging in the space of org with
// budget: within the usable part, or, for one that grows nothing once landed (so that a full space can still be
// tidied), within the whole budget, the part kept for metadata included.
func (u Usage) Stages(org string, budget, add int64, grows bool) error {
	room := budget
	if grows {
		room = Usable(budget)
	}

	if u.Total()+add > room {
		return &StagingError{Org: org, Have: u.Total(), Add: add, Room: room, Waiting: u.Staging}
	}

	return nil
}

// NewContent is the bytes of the distinct contents op puts that held does not: what landing op adds to the history,
// which keeps every content once, beside the live copy, and never prunes it.
func NewContent(op Operation, held func(sum string) bool) int64 {
	var n int64

	seen := map[string]bool{}

	for _, it := range op.Items {
		if it.Action != ActionPut || seen[it.SHA256] || held(it.SHA256) {
			continue
		}

		seen[it.SHA256] = true
		n += it.Size
	}

	return n
}

// FormatSize is n bytes for people: B, KiB, MiB, GiB or TiB, one decimal past KiB.
func FormatSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 3; m /= unit {
		div *= unit
		exp++
	}

	v := float64(n) / float64(div)
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d %ciB", int64(v), "KMGT"[exp])
	}

	return fmt.Sprintf("%.1f %ciB", v, "KMGT"[exp])
}

// ParseSize reads a size: a whole number of bytes, or one with K, M, G or T (KiB, MiB, GiB, TiB, powers of 1024; a
// trailing B and spaces are fine).
func ParseSize(s string) (int64, error) {
	t := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	t = strings.TrimSuffix(strings.TrimSuffix(t, "B"), "I")

	shift := 0

	if t != "" {
		if i := strings.IndexByte("KMGT", t[len(t)-1]); i >= 0 {
			shift, t = 10*(i+1), t[:len(t)-1]
		}
	}

	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil || n < 0 || n > (1<<62)>>shift {
		return 0, fmt.Errorf("size %q: a number of bytes, or one with K, M, G or T (2G, 500MiB)", s)
	}

	return n << shift, nil
}
