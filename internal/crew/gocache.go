package crew

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The Go build cache trim's defaults: how often the ticker measures the cache, and the least cap it takes.
const (
	DefaultGoCacheEvery = time.Hour
	// DefaultGoCacheHoldSlots is how many numbered lock files a hold with <n> stands for, unless hold_slots says.
	DefaultGoCacheHoldSlots = 4
	minGoCacheMax           = 256 << 20
)

// GoCache is the ticker's trim of the machine's Go build cache: off unless the crew file gives a cap. Past Max the
// cache is emptied, as go clean -cache empties it, only while no check runs on the machine: zmina holds every slot of
// the machine's test turn and each lock file Holds names for as long as it empties it, and skips the beat when any of
// them is held or a run waits for the turn.
type GoCache struct {
	// Max is the cap: 20G, 512M, 20GiB. Every is how often the cache is measured (1h). Holds are the lock files the
	// crew's own scripts hold while a check runs outside the test turn (~ allowed): each by its fixed name, a <n> in it
	// standing for the slots 1 to HoldSlots (4, or more when a higher one is there), so that the trim creates and holds
	// every slot a check could start on, not only the ones there; never a glob, which sees only what is there. Dir is the
	// cache, when it is not the one $GOCACHE or the user's cache directory names.
	Max       string   `yaml:"max,omitempty"`
	Every     string   `yaml:"every,omitempty"`
	Holds     []string `yaml:"holds,omitempty"`
	HoldSlots int      `yaml:"hold_slots,omitempty"`
	Dir       string   `yaml:"dir,omitempty"`
}

// UnmarshalYAML reads a cap alone (go_cache: 20G), off, or a block.
func (g *GoCache) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch v := strings.TrimSpace(n.Value); strings.ToLower(v) {
		case "off", "false", "no", "":
			*g = GoCache{}
		default:
			*g = GoCache{Max: v}
		}

		return nil
	case yaml.MappingNode:
		type plain GoCache

		var p plain
		if err := n.Decode(&p); err != nil {
			return fmt.Errorf("go_cache: %w", err)
		}

		*g = GoCache(p)

		return nil
	}

	return fmt.Errorf("go_cache: want a size, off or a block")
}

// MarshalYAML writes nothing for off, the cap alone when it is all the block says, else the block.
func (g GoCache) MarshalYAML() (any, error) {
	switch {
	case g.Max == "" && g.Every == "" && len(g.Holds) == 0 && g.HoldSlots == 0 && g.Dir == "":
		return nil, nil
	case g.Every == "" && len(g.Holds) == 0 && g.HoldSlots == 0 && g.Dir == "":
		return g.Max, nil
	}

	type plain GoCache

	return plain(g), nil
}

// On says whether the ticker trims the cache.
func (g GoCache) On() bool { return strings.TrimSpace(g.Max) != "" }

// MaxBytes is the cap in bytes; 0 when off.
func (g GoCache) MaxBytes() int64 {
	n, _ := parseBytes(g.Max)

	return n
}

// Interval is how often the cache is measured.
func (g GoCache) Interval() time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(g.Every))
	if err != nil || d <= 0 {
		return DefaultGoCacheEvery
	}

	return d
}

// holdSlot is what stands for a slot's number in a hold.
const holdSlot = "<n>"

// HoldPaths are the lock files the trim holds, ~ expanded: each hold by its name, and a hold with <n> as the slots 1 to
// HoldSlots (DefaultGoCacheHoldSlots), or to the highest slot whose file is there when that is higher.
func (g GoCache) HoldPaths() []string {
	var out []string

	for _, h := range g.Holds {
		h = ExpandHome(strings.TrimSpace(h))
		if !strings.Contains(h, holdSlot) {
			out = append(out, h)

			continue
		}

		n := g.HoldSlots
		if n <= 0 {
			n = DefaultGoCacheHoldSlots
		}

		before, after, _ := strings.Cut(h, holdSlot)
		there, _ := filepath.Glob(escapeGlob(before) + "*" + escapeGlob(after))

		for _, p := range there {
			if k, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(p, before), after)); err == nil && k > n {
				n = k
			}
		}

		for k := 1; k <= n; k++ {
			out = append(out, before+strconv.Itoa(k)+after)
		}
	}

	return out
}

// escapeGlob quotes the glob's own characters in a path.
func escapeGlob(p string) string {
	var b strings.Builder

	for _, r := range p {
		if strings.ContainsRune(`*?[\`, r) {
			b.WriteByte('\\')
		}

		b.WriteRune(r)
	}

	return b.String()
}

// CacheDir is the cache to measure and empty: Dir, else $GOCACHE as getenv says it, else go-build in the user's cache
// directory (go env GOCACHE's own default). Empty when there is none, or $GOCACHE is off.
func (g GoCache) CacheDir(getenv func(string) string) string {
	if d := strings.TrimSpace(g.Dir); d != "" {
		return ExpandHome(d)
	}

	switch v := getenv("GOCACHE"); {
	case v == "off":
		return ""
	case v != "":
		return v
	}

	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}

	return filepath.Join(d, "go-build")
}

func (g GoCache) check() error {
	if !g.On() {
		return nil
	}

	if _, err := parseBytes(g.Max); err != nil {
		return fmt.Errorf("go_cache.max %q: %w", g.Max, err)
	}

	if v := strings.TrimSpace(g.Every); v != "" {
		if d, err := time.ParseDuration(v); err != nil || d < time.Minute {
			return fmt.Errorf("go_cache.every %q: a duration of a minute at least, such as 1h", g.Every)
		}
	}

	for _, h := range g.Holds {
		p := ExpandHome(strings.TrimSpace(h))
		if !filepath.IsAbs(p) || strings.ContainsAny(p, "*?[") || strings.Count(p, holdSlot) > 1 {
			return fmt.Errorf("go_cache.holds %q: an absolute path (~ allowed), with at most one <n> for numbered slots; "+
				"never a glob, which holds only the files that are there", h)
		}
	}

	if g.HoldSlots < 0 || g.HoldSlots > 64 {
		return fmt.Errorf("go_cache.hold_slots %d: from 1 to 64", g.HoldSlots)
	}

	if d := strings.TrimSpace(g.Dir); d != "" && !filepath.IsAbs(ExpandHome(d)) {
		return fmt.Errorf("go_cache.dir %q: an absolute path (~ allowed)", g.Dir)
	}

	return nil
}

// parseBytes reads a size in binary units: 20G, 20GB, 20GiB, 512M; at least 256M.
func parseBytes(s string) (int64, error) {
	v := strings.ToUpper(strings.TrimSpace(s))
	v = strings.TrimSuffix(strings.TrimSuffix(v, "IB"), "B")

	var shift uint

	switch {
	case strings.HasSuffix(v, "T"):
		shift = 40
	case strings.HasSuffix(v, "G"):
		shift = 30
	case strings.HasSuffix(v, "M"):
		shift = 20
	default:
		return 0, fmt.Errorf("a size such as 20G or 512M")
	}

	f, err := strconv.ParseFloat(strings.TrimSpace(v[:len(v)-1]), 64)
	if err != nil || !(f > 0 && f < 1<<20) { // NaN fails
		return 0, fmt.Errorf("a size such as 20G or 512M")
	}

	n := int64(f * float64(int64(1)<<shift))
	if n < minGoCacheMax {
		return 0, fmt.Errorf("256M at least")
	}

	return n, nil
}
