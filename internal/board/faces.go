package board

import (
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"sync"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
)

// FaceCount is how many drawn faces the board has (web/src/assets/faces/face-01..24.svg).
const FaceCount = 24

// FacesPath is where the cockpit keeps which face each seat was given, per crew key; a variable so tests can move it.
var FacesPath = func() string { return crew.ExpandHome("~/.zmina/ui-faces.json") }

var uiFacesMu sync.Mutex

// Faces is crew key → role → face (1..FaceCount). A role's copies (dev#2) are the same person: they take its face.
type Faces map[string]map[string]int

// FaceFor is where a seat starts looking: FNV-1a of its name, 1..FaceCount.
func FaceFor(seat string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seat))

	return int(h.Sum32()%FaceCount) + 1
}

// Give hands every role of the board that has no face one (FNV-1a of its name, the next free on a collision inside its
// crew) and reports whether it gave any. A face once given never moves; a crew past FaceCount seats shares them.
func (f Faces) Give(seats []Seat) bool {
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

		n := FaceFor(role)
		for i := 0; i < FaceCount && taken[n]; i++ {
			n = n%FaceCount + 1
		}

		m[role], gave = n, true
	}

	return gave
}

// WithFaces puts each seat's face on the board: on its seats and on what is busy. The faces given are kept in
// FacesPath; a file that does not read starts empty, and one that cannot be written leaves the faces for this run.
func WithFaces(b *Board) {
	uiFacesMu.Lock()
	defer uiFacesMu.Unlock()

	f := Faces{}
	if raw, err := os.ReadFile(FacesPath()); err == nil {
		_ = json.Unmarshal(raw, &f)
	}

	if f.Give(b.Seats) {
		if raw, err := json.MarshalIndent(f, "", "  "); err == nil {
			path := FacesPath()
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
