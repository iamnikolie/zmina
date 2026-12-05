package rule

import (
	"testing"
	"time"
)

const gib = 1 << 20 // KiB

func ptr[T any](v T) *T { return &v }

// goodSeat is a Linux case that meets every fact of the seat rule.
func goodSeat() SeatFacts {
	return SeatFacts{
		Role:       "dev",
		Instances:  2,
		Max:        4,
		Queued:     []SeatQueued{{Task: "T-9", Instance: "dev#2", Waited: 45 * time.Minute}, {Task: "T-8", Instance: "dev", Waited: 5 * time.Minute}},
		Host:       HostLinux,
		Avail:      8 * gib,
		Seats:      []int64{gib / 2, gib, gib / 4},
		Full:       ptr(0.2),
		Plan:       "claude",
		Pace:       &SeatPace{Used: 30, Line: 50},
		Windows:    []SeatWindow{{Name: "five_hour", Used: 40, Fresh: true}, {Name: "seven_day", Used: 30, Fresh: true}},
		Checkpoint: 90,
	}
}

// goodDarwin is a macOS case that meets every fact.
func goodDarwin() SeatFacts {
	f := goodSeat()
	f.Host, f.Avail, f.Seats, f.Full = HostDarwin, 0, nil, nil
	f.Level, f.Held = 1, ptr(0)

	return f
}

func TestSeatYes(t *testing.T) {
	for name, f := range map[string]SeatFacts{"linux": goodSeat(), "darwin": goodDarwin()} {
		v := Seat(f)
		if v.Answer != Yes {
			t.Fatalf("%s: answer %q, failed %+v", name, v.Answer, v.Failed())
		}

		if v.By() != "rule seat v1" {
			t.Fatalf("%s: by %q", name, v.By())
		}

		for _, fact := range v.Facts {
			if !fact.Held || fact.Name == "" || fact.Want == "" || fact.Got == "" {
				t.Errorf("%s: fact %+v: want held, with name, want and got", name, fact)
			}
		}
	}
}

// TestSeatOneFactFails changes one fact of a good case at a time: the answer is owner and the failed facts are the ones named.
func TestSeatOneFactFails(t *testing.T) {
	cases := []struct {
		name   string
		darwin bool
		facts  []string
		change func(*SeatFacts)
	}{
		{"decide", false, []string{"ask marks"}, func(f *SeatFacts) { f.Decide = true }},
		{"security", false, []string{"ask marks"}, func(f *SeatFacts) { f.Security = true }},
		{"no instances", false, []string{"instances", "cap"}, func(f *SeatFacts) { f.Instances = 0 }},
		{"nothing queued", false, []string{"queue"}, func(f *SeatFacts) { f.Queued = nil }},
		{"queued not long", false, []string{"queue"}, func(f *SeatFacts) { f.Queued = f.Queued[1:] }},
		{"queued just under", false, []string{"queue"}, func(f *SeatFacts) { f.Queued[0].Waited = SeatWait - time.Second }},
		{"no max", false, []string{"cap"}, func(f *SeatFacts) { f.Max = 0 }},
		{"at max", false, []string{"cap"}, func(f *SeatFacts) { f.Max = 2 }},
		{"over nine", false, []string{"cap"}, func(f *SeatFacts) { f.Instances, f.Max = 9, 12 }},
		{"avail not read", false, []string{"memory after start", "memory per seat"}, func(f *SeatFacts) { f.Avail = 0 }},
		{"no seat measured", false, []string{"memory after start", "memory per seat"}, func(f *SeatFacts) { f.Seats = nil }},
		{"a seat at zero", false, []string{"memory after start", "memory per seat"}, func(f *SeatFacts) { f.Seats = append(f.Seats, 0) }},
		{"under the floor", false, []string{"memory after start"}, func(f *SeatFacts) {
			f.Avail, f.Seats = 2*gib, []int64{gib / 8}
		}},
		{"under three seats", false, []string{"memory per seat"}, func(f *SeatFacts) {
			f.Avail, f.Seats = 10*gib, []int64{3 * gib}
		}},
		{"pressure not read", false, []string{"memory pressure"}, func(f *SeatFacts) { f.Full = nil }},
		{"pressure", false, []string{"memory pressure"}, func(f *SeatFacts) { f.Full = ptr(1.0) }},
		{"darwin warning", true, []string{"memory pressure"}, func(f *SeatFacts) { f.Level = 2 }},
		{"darwin level unread", true, []string{"memory pressure"}, func(f *SeatFacts) { f.Level = 0 }},
		{"darwin held", true, []string{"held starts"}, func(f *SeatFacts) { f.Held = ptr(1) }},
		{"darwin log unread", true, []string{"held starts"}, func(f *SeatFacts) { f.Held = nil }},
		{"other host", false, []string{"host"}, func(f *SeatFacts) { f.Host = "windows" }},
		{"no pace", false, []string{"pace"}, func(f *SeatFacts) { f.Pace = nil }},
		{"ahead of pace", false, []string{"pace"}, func(f *SeatFacts) { f.Pace.Used = 60 }},
		{"on the line", false, []string{"pace"}, func(f *SeatFacts) { f.Pace.Used = 50 }},
		{"pace estimated", false, []string{"pace"}, func(f *SeatFacts) { f.Pace.Estimated = true }},
		{"checkpoint off", false, []string{"checkpoint"}, func(f *SeatFacts) { f.Checkpoint = 0 }},
		{"no window", false, []string{"checkpoint"}, func(f *SeatFacts) { f.Windows = nil }},
		{"window stale", false, []string{"checkpoint"}, func(f *SeatFacts) { f.Windows[0].Fresh = false }},
		{"window at checkpoint", false, []string{"checkpoint"}, func(f *SeatFacts) { f.Windows[1].Used = 90 }},
	}

	for _, c := range cases {
		f := goodSeat()
		if c.darwin {
			f = goodDarwin()
		}

		f.Queued = append([]SeatQueued(nil), f.Queued...)
		f.Windows = append([]SeatWindow(nil), f.Windows...)
		if f.Pace != nil {
			f.Pace = ptr(*f.Pace)
		}

		c.change(&f)

		v := Seat(f)
		if v.Answer != Owner {
			t.Errorf("%s: answer %q, want owner", c.name, v.Answer)

			continue
		}

		var failed []string
		for _, x := range v.Failed() {
			failed = append(failed, x.Name)
		}

		if len(failed) != len(c.facts) {
			t.Errorf("%s: failed %v, want %v", c.name, failed, c.facts)

			continue
		}

		for i := range failed {
			if failed[i] != c.facts[i] {
				t.Errorf("%s: failed %v, want %v", c.name, failed, c.facts)

				break
			}
		}
	}
}

func TestSeatGot(t *testing.T) {
	v := Seat(goodSeat())

	want := map[string]string{
		"instances":          "dev has 2",
		"queue":              "T-9 45m at dev#2 (2 queued)",
		"cap":                "2 to 3 of 4",
		"memory after start": "8.0 GiB less 512 MiB = 7.5 GiB",
		"memory per seat":    "7.5 GiB left, median seat 512 MiB of 3",
		"memory pressure":    "full avg10 0.20%",
		"pace":               "claude 30% with 50% of the week gone",
		"checkpoint":         "claude: five_hour 40%, seven_day 30% of 90%",
	}

	for _, f := range v.Facts {
		if w, ok := want[f.Name]; ok && f.Got != w {
			t.Errorf("%s: got %q, want %q", f.Name, f.Got, w)
		}
	}
}

func TestMedian(t *testing.T) {
	for _, c := range []struct {
		in   []int64
		want int64
		ok   bool
	}{
		{nil, 0, false},
		{[]int64{5}, 5, true},
		{[]int64{9, 1, 5}, 5, true},
		{[]int64{4, 2, 8, 6}, 5, true},
		{[]int64{4, -1}, 0, false},
	} {
		got, ok := median(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("median(%v) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
