package shift

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/twin"
)

// seedTwinMemory seeds a twin's memory folder on this node before its copy starts (twin.Seed): the copy's first session then reads
// what the role remembered in its project memory before it was a twin, and its twins are sent it. Once per node; a seed that cannot
// be done now is said in the log and taken up by the next start, which it never holds back.
func (s *Shift) seedTwinMemory(name string, r *crew.Role) {
	if !r.IsClaude() || len(s.Crew.TwinPeers(r)) == 0 {
		return
	}

	src := twin.MemorySource(s.Crew.Namespace, r.Dir)

	rec, changed, err := twin.Seed(s.Crew.Layout(), r.Name, s.Crew.Here, src, s.Now())

	switch {
	case err != nil:
		s.log(name, "twin-seed", "", fmt.Sprintf("its memory folder was not seeded from %s: %v; the next start tries again", src, err))
	case changed && rec.State == twin.SeedDone:
		s.log(name, "twin-seed", "", fmt.Sprintf("its memory folder was seeded from %s: %d files, %d beside a twin's", rec.From,
			rec.Files, rec.Conflicts))
	case changed && rec.State == twin.SeedSkipped:
		s.log(name, "twin-seed", "", "its memory folder was not seeded: "+rec.Why)
	}
}
