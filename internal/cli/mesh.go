package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/usage"
)

// This node in the mesh: its directory, its crews by the names other nodes use, its peers, the transport and the lines that cross.

// PeerTimeout bounds one session with one peer, on top of its hold.
const PeerTimeout = 30 * time.Second

// MeshDir is this machine's (this user's) node: ~/.zmina/mesh.
func MeshDir() string { return crew.ExpandHome("~/.zmina/mesh") }

// CrewKeys are this node's crews by the names other nodes use.
func CrewKeys() []string {
	var out []string
	for _, c := range LocalCrews("") {
		out = append(out, c.Key)
	}

	return out
}

// LocalCrew resolves a crew of this node by the name other nodes use; "" is the default crew, or the only one.
func LocalCrew(key string) (usage.Crew, error) {
	crews := LocalCrews("")

	i := slices.IndexFunc(crews, func(c usage.Crew) bool { return c.Key == key })
	if key == "" {
		i = slices.IndexFunc(crews, func(c usage.Crew) bool { return c.Key == "default" })
		if i < 0 && len(crews) == 1 {
			i = 0
		}
	}

	if i < 0 {
		return usage.Crew{}, fmt.Errorf("no crew %q here (crews: %s)", key, strings.Join(CrewKeys(), ", "))
	}

	return crews[i], nil
}

// PeerOf is the address book's entry for a node; a node not in it takes what an older zmina takes.
func PeerOf(me *mesh.Node, name string) mesh.Peer {
	book, _ := me.Peers()
	for _, p := range book {
		if p.Name == name {
			return p
		}
	}

	return mesh.Peer{Name: name}
}

// QuoteSafe takes out of a remote body what would let it pass for more than one quoted note: every quote mark and
// bracket that reads as one becomes ", every dot or bullet that reads as the dispatcher line's separator becomes -.
func QuoteSafe(body string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Pi, unicode.Pf) || strings.ContainsRune(QuoteLike, r):
			return '"'
		case strings.ContainsRune(BulletLike, r):
			return '-'
		}

		return r
	}, body)
}

const (
	QuoteLike  = "«»‹›≪≫〈〉《》⟨⟩❮❯❬❭⟪⟫「」『』〔〕【】＂＜＞"
	BulletLike = "·•∙⋅・･‧◦●○⦁⸱᛫⁃∘"
)

// CrewLineStore is where the crew keeps the lines that cross to other crews.
func CrewLineStore(c *crew.Crew) message.CrewLineStore {
	return message.CrewLineStore{Dir: filepath.Join(c.StateDir(), "crewlines")}
}

// Transport is how this command reaches another node: the test's pipes when set, else the address book's ssh or command.
func (a *App) Transport() mesh.Transport {
	if a.PushTransport != nil {
		return a.PushTransport
	}

	return mesh.Exec{}
}

// AcrossFrom is where a line or a task request to a role on another node goes from: this node, the role's node, the
// crew's name (here and there alike) and the calling role.
type AcrossFrom struct {
	Me              *mesh.Node
	Node, Key, From string
}

// Refusedf is a refusal for good: a rejected receipt with the reason goes back to the writer.
func Refusedf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", mesh.ErrRefused, fmt.Sprintf(format, args...))
}

// PullBase is the base a pull sends: the hash of no file, so the node's compare and swap never matches it and nothing is written
// there; the node answers with the file it holds (a conflict) or that it holds this node's file already.
const PullBase = "0000000000000000000000000000000000000000000000000000000000000000"

// CrewSyncRefusal is why a push to the peer is not even tried, "" when its last session said crew_sync: a zmina from before
// the push does not know the op, so the owner's node never sends it one (the same guard as a certificate with an expiry,
// checkLife).
func CrewSyncRefusal(p mesh.Peer) string {
	switch {
	case p.Cert == nil || p.OK.IsZero():
		return fmt.Sprintf("%s: no session with it yet, so it has not said crew_sync: zmina node sync first", p.Name)
	case !p.CrewSync:
		return fmt.Sprintf("%s did not say crew_sync in its last session: a zmina from before crew push, or no session since this one "+
			"was installed: update it, then zmina node sync", p.Name)
	}

	return ""
}

// FarIDRe is <node>/<id>: a node's name, a slash, and the rest.
var FarIDRe = regexp.MustCompile(`^([^/\s]+)/(\S+)$`)

// PeerActTimeout is how long an answer to a peer's item may take: one session there, through its relays if any.
const PeerActTimeout = 30 * time.Second
