package cmd

import (
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"sync"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
)

// faceCount is how many drawn faces the board has (web/src/assets/faces/face-01..24.svg).
const faceCount = 24

// uiFacesPath is where the cockpit keeps which face each seat was given, per crew key; a variable so tests can move it.
var uiFacesPath = func() string { return crew.ExpandHome("~/.zmina/ui-faces.json") }

var uiFacesMu sync.Mutex

// uiFaces is crew key → role → face (1..faceCount). A role's copies (dev#2) are the same person: they take its face.
type uiFaces map[string]map[string]int

// faceFor is where a seat starts looking: FNV-1a of its name, 1..faceCount.
func faceFor(seat string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seat))

	return int(h.Sum32()%faceCount) + 1
}

// give hands every role of the board that has no face one (FNV-1a of its name, the next free on a collision inside its
// crew) and reports whether it gave any. A face once given never moves; a crew past faceCount seats shares them.
func (f uiFaces) give(seats []uiSeat) bool {
	gave := false

	for _, s := range seats {
		m := f[s.At]
		if m == nil {
			m = map[string]int{}
			f[s.At] = m
		}

		role := route.Base(s.Role)
		if m[role] != 0 {
			continue
		}

		taken := map[int]bool{}
		for _, n := range m {
			taken[n] = true
		}

		n := faceFor(role)
		for i := 0; i < faceCount && taken[n]; i++ {
			n = n%faceCount + 1
		}

		m[role], gave = n, true
	}

	return gave
}

// withFaces puts each seat's face on the board: on its seats and on what is busy. The faces given are kept in
// uiFacesPath; a file that does not read starts empty, and one that cannot be written leaves the faces for this run.
func withFaces(b *uiBoard) {
	uiFacesMu.Lock()
	defer uiFacesMu.Unlock()

	f := uiFaces{}
	if raw, err := os.ReadFile(uiFacesPath()); err == nil {
		_ = json.Unmarshal(raw, &f)
	}

	if f.give(b.Seats) {
		if raw, err := json.MarshalIndent(f, "", "  "); err == nil {
			path := uiFacesPath()
			if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
				tmp := path + ".tmp"
				if os.WriteFile(tmp, raw, 0o600) == nil {
					_ = os.Rename(tmp, path)
				}
			}
		}
	}

	for i, s := range b.Seats {
		b.Seats[i].Face = f[s.At][route.Base(s.Role)]
	}

	for i, r := range b.Busy {
		b.Busy[i].Face = f[r.At][route.Base(r.Role)]
	}
}
