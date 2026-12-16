package meshing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/spf13/cobra"
)

const (
	// syncEvery is how often the ticker syncs the node; every crew's ticker tries, the first one in a round wins.
	syncEvery = 50 * time.Second
	// syncHold is how long the ticker's round keeps each session open, its pulls waiting at the peer, so lines move
	// within seconds: one ssh session per peer per minute, idle while nothing moves, done before the next tick.
	syncHold = 40 * time.Second
)

func init() { commands.Add(cli.GroupSetup, build((*area).nodeCommand)) }

func (a *area) nodeCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "node",
		Short: "This machine as a node: crews on other machines (or users) reach this one's crews, no hub between",
	}

	c.AddCommand(a.nodeInit(), a.nodeSign(), a.nodeAccept(), a.nodeEnroll(), a.nodePeer(), a.nodeLs(), a.nodeSync(),
		a.nodeRenew(), a.nodeRevoke(), a.nodeStrict(), a.nodeServe(), a.nodeDrop())

	return c
}

func defaultNodeName() string {
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")

	name := strings.ToLower(host)
	if u, err := user.Current(); err == nil && u.Username != "" {
		name += "-" + u.Username
	}

	return strings.Map(func(r rune) rune {
		if strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789._-", r) {
			return r
		}

		return '-'
	}, name)
}

func (a *area) nodeInit() *cobra.Command {
	var (
		name        string
		owner, asJS bool
	)

	c := &cobra.Command{
		Use:   "init [--name <node>] [--owner] [--json]",
		Short: "Give this machine its node key; --owner also makes the owner key here and certifies this node with it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				name = defaultNodeName()
			}

			r, err := mesh.Init(localnode.MeshDir(), name)
			if err != nil {
				return err
			}

			if owner {
				if err := mesh.MakeOwner(localnode.MeshDir(), time.Now()); err != nil {
					return err
				}

				fmt.Fprintf(a.Out, "node %s · holds the owner key (%s): keep it on this machine only\n", name,
					filepath.Join(localnode.MeshDir(), "owner.key"))

				return nil
			}

			if asJS {
				return json.NewEncoder(a.Out).Encode(r)
			}

			if _, err := localnode.Open(); err == nil {
				fmt.Fprintf(a.Out, "node %s · certified\n", name)

				return nil
			}

			raw, _ := json.Marshal(r)
			fmt.Fprintf(a.Out, "node %s · waits for the owner's certificate. On the owner's node:\n"+
				"  echo '%s' | zmina node sign | <reach this machine> zmina node accept\n"+
				"or there: zmina node enroll %s --cmd '<command that reaches this machine's zmina>'\n", name, raw, name)

			return nil
		},
	}

	c.Flags().StringVar(&name, "name", "", "the node's name (default <host>-<user>)")
	c.Flags().BoolVar(&owner, "owner", false, "make the owner key here: the first node of the mesh")
	c.Flags().BoolVar(&asJS, "json", false, "print the request to sign as JSON")

	return c
}

func (a *area) nodeSign() *cobra.Command {
	var days int

	c := &cobra.Command{
		Use:   "sign [--days <n>]",
		Short: "On the owner's node: read a node's request (zmina node init --json) on stdin, print its certificate",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			life, err := certLife(days)
			if err != nil {
				return err
			}

			var r mesh.Request
			if err := json.NewDecoder(cmd.InOrStdin()).Decode(&r); err != nil {
				return fmt.Errorf("request: %w", err)
			}

			me, err := localnode.Open()
			if err != nil {
				return err
			}

			if err := checkLife(me, life); err != nil {
				return err
			}

			g, err := mesh.SignRequestFor(localnode.MeshDir(), r, time.Now(), life)
			if err != nil {
				return err
			}

			return json.NewEncoder(a.Out).Encode(g)
		},
	}

	daysFlag(c, &days)

	return c
}

func (a *area) nodeAccept() *cobra.Command {
	return &cobra.Command{
		Use:   "accept",
		Short: "Store the owner's certificate for this node (zmina node sign's output, on stdin)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var g mesh.Grant
			if err := json.NewDecoder(cmd.InOrStdin()).Decode(&g); err != nil {
				return fmt.Errorf("certificate: %w", err)
			}

			if err := mesh.Accept(localnode.MeshDir(), g); err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "node %s · certified\n", g.Cert.Name)

			return nil
		},
	}
}

// addrFlags are a peer's address on the command line: --ssh or --cmd.
func addrFlags(c *cobra.Command, a *mesh.Addr) {
	c.Flags().StringVar(&a.SSH, "ssh", "", "[user@]host: ssh there and run its zmina (may be told to other nodes)")
	c.Flags().StringVar(&a.Cmd, "cmd", "", "a command line here that runs the peer's zmina, e.g. "+
		"'ssh box sudo -n -iu ops zmina' (never told to other nodes)")
}

func (a *area) nodeEnroll() *cobra.Command {
	var (
		addr mesh.Addr
		days int
	)

	c := &cobra.Command{
		Use:   "enroll <node> (--ssh <host> | --cmd <command>) [--days <n>]",
		Short: "On the owner's node: make a node at that address, certify it, add it as a peer, and hold the first session with it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if !mesh.ValidName(name) {
				return fmt.Errorf("node name %q: use letters, digits, '.', '_' and '-'", name)
			}

			if err := addr.Check(); err != nil {
				return err
			}

			life, err := certLife(days)
			if err != nil {
				return err
			}

			me, err := localnode.Open()
			if err != nil {
				return err
			}

			if !me.IsOwner() {
				return errors.New("this node does not hold the owner key: enroll from the owner's node")
			}

			if err := checkLife(me, life); err != nil {
				return err
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()

			out, err := peercli.RunPeer(ctx, addr, nil, "node", "init", "--name", name, "--json")
			if err != nil {
				return err
			}

			var r mesh.Request
			if err := json.Unmarshal(out, &r); err != nil {
				return fmt.Errorf("its zmina answered %q: is it new enough (zmina node)?", strings.TrimSpace(string(out)))
			}

			g, err := mesh.SignRequestFor(localnode.MeshDir(), r, time.Now(), life)
			if err != nil {
				return err
			}

			raw, _ := json.Marshal(g)
			if _, err := peercli.RunPeer(ctx, addr, raw, "node", "accept"); err != nil {
				return err
			}

			if err := addPeer(me, name, addr, nil); err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "node %s · certified, a peer at %s\n", name, addr)

			a.firstSession(cmd.Context(), me, name)

			return nil
		},
	}

	addrFlags(c, &addr)
	daysFlag(c, &days)

	return c
}

// firstSession is the one exchange with a node just enrolled that zmina node sync --peer would run: both sides prove
// their keys and tell what they take, so a crew push to it works at once. Enroll has succeeded before this: a session
// that does not come off is a warning, and the owner runs zmina node sync when the node can be reached.
func (a *area) firstSession(ctx context.Context, me *mesh.Node, name string) {
	ss, err := a.syncRound(ctx, me, name)
	if err == nil {
		switch len(ss) {
		case 1:
			err = ss[0].Err
		default:
			err = errors.New("no peer with an address")
		}
	}

	if err != nil {
		fmt.Fprintf(a.Err, "zmina: warning: no first session with %s yet (%s): run zmina node sync before zmina crew push\n",
			name, mesh.Plain(err.Error()))

		return
	}

	fmt.Fprintln(a.Out, sessionLine(ss[0]))
}

// addPeer adds a peer, or another address of one, by the owner's hand; relay, when not nil, sets whether it may
// carry for the nodes it says it reaches.
func addPeer(me *mesh.Node, name string, addr mesh.Addr, relay *bool) error {
	if name == me.Name {
		return errors.New("that is this node")
	}

	return me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		i := slices.IndexFunc(ps, func(p mesh.Peer) bool { return p.Name == name })
		if i < 0 {
			ps = append(ps, mesh.Peer{Name: name, Source: "hand"})
			i = len(ps) - 1
		}

		// The owner's hand replaces what other nodes told. No address: only the relay word changes.
		ps[i].Source = "hand"
		if addr != (mesh.Addr{}) {
			ps[i].Err = ""
			if !slices.Contains(ps[i].Addrs, addr) {
				ps[i].Addrs = append([]mesh.Addr{addr}, ps[i].Addrs...)
			}
		}

		if relay != nil {
			ps[i].Relay = *relay
		}

		return ps
	})
}

func (a *area) nodePeer() *cobra.Command {
	c := &cobra.Command{
		Use:   "peer",
		Short: "This node's address book by hand: add or remove a peer",
	}

	var (
		addr  mesh.Addr
		relay bool
	)

	add := &cobra.Command{
		Use:   "add <node> (--ssh <host> | --cmd <command> | --relay[=false])",
		Short: "Add a peer (already certified) or another address of one; --relay lets it carry for nodes it reaches",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !mesh.ValidName(args[0]) {
				return fmt.Errorf("node name %q: use letters, digits, '.', '_' and '-'", args[0])
			}

			// --relay alone marks a peer that calls in (no address of its own here).
			if addr != (mesh.Addr{}) || !cmd.Flags().Changed("relay") {
				if err := addr.Check(); err != nil {
					return err
				}
			}

			me, err := localnode.Open()
			if err != nil {
				return err
			}

			var setRelay *bool
			if cmd.Flags().Changed("relay") {
				setRelay = &relay
			}

			if err := addPeer(me, args[0], addr, setRelay); err != nil {
				return err
			}

			line := "peer " + args[0]
			if addr != (mesh.Addr{}) {
				line += " at " + addr.String()
			}

			if setRelay != nil {
				line += map[bool]string{true: " · relay", false: " · no relay"}[relay]
			}

			fmt.Fprintln(a.Out, line)

			return nil
		},
	}
	addrFlags(add, &addr)
	add.Flags().BoolVar(&relay, "relay", false, "let this peer carry envelopes and tunnels for the nodes it says it "+
		"reaches (--relay=false takes it back); without it a peer's claim to reach a node routes nothing")

	rm := &cobra.Command{
		Use:   "rm <node>",
		Short: "Forget a peer (another node may tell of it again; its certificate still counts)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			me, err := localnode.Open()
			if err != nil {
				return err
			}

			found := false
			err = me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
				return slices.DeleteFunc(ps, func(p mesh.Peer) bool {
					found = found || p.Name == args[0]

					return p.Name == args[0]
				})
			})
			if err != nil {
				return err
			}

			if !found {
				return fmt.Errorf("no peer %s", args[0])
			}

			fmt.Fprintf(a.Out, "forgot %s\n", args[0])

			return nil
		},
	}

	c.AddCommand(add, rm)

	return c
}

// nodeView is `zmina node ls --json`.
type nodeView struct {
	Name  string   `json:"name"`
	Owner bool     `json:"owner"`
	Crews []string `json:"crews"`
	// CrewFiles maps each crew to its file's absolute path, so another node can name a crew of this one with --crew,
	// which every zmina reads the same way (the default crew too, whatever $ZMINA_CREW says here).
	CrewFiles map[string]string `json:"crew_files,omitempty"`
	// Dispatchers maps a crew to its dispatcher's session name: the name a SendMessage from it shows, so a
	// dispatcher can tell which <node>/<crew> to answer with zmina tell.
	Dispatchers map[string]string `json:"dispatchers,omitempty"`
	// Health is how each crew of this node stands: what it tells its peers in a hello.
	Health []mesh.CrewHealth `json:"health,omitempty"`
	Peers  []mesh.Peer       `json:"peers"`
	Outbox []mesh.Envelope   `json:"outbox"`
	// Stuck is why an envelope of Outbox looks like it will not leave by itself, by its id (mesh.Stuck).
	Stuck map[string]string `json:"stuck,omitempty"`
	// StrictRequests: this node refuses owner requests that name no node (zmina node strict on).
	StrictRequests bool `json:"strict_requests,omitempty"`
	// Cert is where this node's certificate stands; PeerCerts is the same for each peer's the book holds.
	Cert      *certView           `json:"cert,omitempty"`
	PeerCerts map[string]certView `json:"peer_certs,omitempty"`
	// Revoked is the revocation list this node holds, the highest it has seen; absent while there is none.
	Revoked *mesh.Revocations `json:"revoked,omitempty"`
}

func (a *area) nodeLs() *cobra.Command {
	var asJS bool

	c := &cobra.Command{
		Use:   "ls [--json]",
		Short: "This node, its crews, the peers it knows and how the last try went, what waits to leave",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			me, err := localnode.Open()
			if err != nil {
				return err
			}

			v := nodeView{Name: me.Name, Owner: me.IsOwner(), Crews: localnode.CrewKeys(), CrewFiles: crewFiles(), Dispatchers: crewDispatchers(), Health: localnode.CrewHealth(),
				StrictRequests: me.StrictRequests}
			if v.Peers, err = me.Peers(); err != nil {
				return err
			}

			if v.Outbox, err = me.Outbox(); err != nil {
				return err
			}

			now := time.Now()

			for _, e := range v.Outbox {
				if why := mesh.Stuck(e, me.Name, v.Peers, now); why != "" {
					if v.Stuck == nil {
						v.Stuck = map[string]string{}
					}

					v.Stuck[e.ID] = why
				}
			}

			own := viewCert(me.Cert, now)
			v.Cert, v.PeerCerts = &own, map[string]certView{}

			for _, p := range v.Peers {
				if p.Cert != nil {
					v.PeerCerts[p.Name] = viewCert(*p.Cert, now)
				}
			}

			list, err := me.Revocations()
			if err != nil {
				return err
			}

			if list.Version > 0 {
				v.Revoked = &list
			}

			if asJS {
				return json.NewEncoder(a.Out).Encode(v)
			}

			owner := ""
			if v.Owner {
				owner = " · owner"
			}

			crews := make([]string, 0, len(v.Crews))
			for _, c := range v.Crews {
				word := c
				if d := v.Dispatchers[c]; d != "" {
					word += " (" + d + ")"
				}

				if i := slices.IndexFunc(v.Health, func(h mesh.CrewHealth) bool { return h.Crew == c }); i >= 0 && !v.Health[i].Running() {
					word += " [" + silentOr(v.Health[i], now, now) + "]"
				}

				crews = append(crews, word)
			}

			if v.StrictRequests {
				owner += " · strict requests"
			}

			fmt.Fprintf(a.Out, "node %s%s · crews: %s\n", v.Name, owner, strings.Join(crews, ", "))

			level, text := peercli.CertLine(me.Cert, now)
			fmt.Fprintf(a.Out, "  certificate%s: %s\n", map[string]string{"ok": "", "warn": " [warn]", "fail": " [fail]"}[level], text)

			if v.Revoked != nil {
				var names []string
				for _, r := range v.Revoked.Revoked {
					names = append(names, fmt.Sprintf("%s (key %s…)", r.Name, keyWord(r.Key)))
				}

				fmt.Fprintf(a.Out, "  revoked (list version %d): %s\n", v.Revoked.Version, strings.Join(names, ", "))
			}

			for _, p := range v.Peers {
				fmt.Fprintf(a.Out, "  %s%s\n", peerLine(p, now), peerCertNote(p, now, list))
			}

			for _, line := range nodeLsPlacement(v.CrewFiles, v.Health, v.Peers) {
				fmt.Fprintln(a.Out, line)
			}

			for _, line := range nodeLsOrgs(me.Name, me.Owner, v.Peers) {
				fmt.Fprintln(a.Out, line)
			}

			for _, e := range v.Outbox {
				stuck := ""
				if why := v.Stuck[e.ID]; why != "" {
					stuck = fmt.Sprintf(" [stuck: %s; to drop it: zmina node drop %s]", why, e.ID)
				}

				fmt.Fprintf(a.Out, "  waits: %s → %s, since %s: %s%s\n", e.From, e.To, ago(e.At, now), txt.Clip(e.Body, 60), stuck)
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJS, "json", false, "print as JSON")

	return c
}

func peerLine(p mesh.Peer, now time.Time) string {
	parts := []string{p.Name, p.Source}
	if p.Relay {
		parts = append(parts, "relay")
	}

	var addrs []string
	for _, ad := range p.Addrs {
		addrs = append(addrs, ad.String())
	}

	switch {
	case len(addrs) > 0:
		parts = append(parts, "at "+strings.Join(addrs, " | "))
	case len(p.Through) > 0:
		parts = append(parts, "through "+strings.Join(p.Through, ", "))
	default:
		parts = append(parts, "no way there: it calls in")
	}

	if p.Cert == nil {
		parts = append(parts, "not met yet")
	}

	if !p.OK.IsZero() {
		parts = append(parts, "last ok "+now.Sub(p.OK).Round(time.Second).String()+" ago")

		if p.TerminalV2 {
			parts = append(parts, "terminal_v2")
		} else {
			parts = append(parts, "no terminal_v2")
		}

		if p.CrewSync {
			parts = append(parts, "crew_sync")
		} else {
			parts = append(parts, "no crew_sync")
		}

		if p.OrgV1 {
			parts = append(parts, "org_v1")
		} else {
			parts = append(parts, "no org_v1")
		}

		// Lines between an organization's crews go to and through it only when it says so.
		if p.OrgLines {
			parts = append(parts, "org_lines")
		} else {
			parts = append(parts, "no org_lines")
		}
	}

	if p.Err != "" {
		parts = append(parts, "failed: "+p.Err)
	}

	if len(p.Orgs) > 0 {
		orgs := make([]string, 0, len(p.Orgs))
		for _, o := range p.Orgs {
			orgs = append(orgs, fmt.Sprintf("%s rev %d", o.Name, o.Rev))
		}

		parts = append(parts, "orgs: "+strings.Join(orgs, ", "))
	}

	if len(p.Crews) > 0 {
		crews := make([]string, 0, len(p.Crews))

		for _, h := range p.Crews {
			word := h.Crew
			if h.Silent(p.CrewsAt, now) > 0 || !h.Running() {
				word += " [" + silentOr(h, p.CrewsAt, now) + "]"
			}

			crews = append(crews, word)
		}

		parts = append(parts, "crews: "+strings.Join(crews, ", ")+localnode.SeenAgo(p.CrewsAt, now))
	}

	return strings.Join(parts, " · ")
}

// silentOr is what node ls says of a crew that is not running: a warning when its ticker has been silent past mesh.SilentAfter as
// of now (counting the time since its node told it), else why.
func silentOr(h mesh.CrewHealth, at, now time.Time) string {
	if d := h.Silent(at, now); d > 0 {
		return "warn: " + mesh.SilentWords(d)
	}

	return h.Why()
}

func ago(at string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return at
	}

	return now.Sub(t).Round(time.Second).String() + " ago"
}

func (a *area) nodeSync() *cobra.Command {
	var only string

	c := &cobra.Command{
		Use:   "sync [--peer <node>]",
		Short: "One round now: meet every peer that has an address, hand what is for it, take what it has (the ticker does this every minute)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			me, err := localnode.Open()
			if err != nil {
				return err
			}

			ss, err := a.syncRound(cmd.Context(), me, only)
			if err != nil {
				return err
			}

			if len(ss) == 0 {
				fmt.Fprintln(a.Out, "no peer with an address")
			}

			var failed int

			for _, s := range ss {
				fmt.Fprintln(a.Out, sessionLine(s))

				if s.Err != nil {
					failed++
				}
			}

			if failed > 0 {
				return &cli.ExitError{Code: 1, Msg: fmt.Sprintf("%d of %d peers failed", failed, len(ss))}
			}

			return nil
		},
	}

	c.Flags().StringVar(&only, "peer", "", "only this peer")

	return c
}

// syncRound is one round by hand, what zmina node sync does: under the sync lock, this node's own typed reports go
// to its crews, then one session runs with every peer that has an address, or with only that one when it is set.
func (a *area) syncRound(ctx context.Context, me *mesh.Node, only string) ([]mesh.Session, error) {
	release, ok := me.TrySync()
	if !ok {
		return nil, errors.New("another zmina is syncing this node right now")
	}
	defer release()

	if err := a.pumpLocalReports(); err != nil {
		return nil, err
	}

	me.MarkSync()
	me.CrewLines = a.crewLinesFrom()
	me.OrgLines = true
	me.Answer = a.answerServices()

	return me.Sync(ctx, a.MeshTransport(), []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(), only,
		peerTimeout, 0, time.Now), nil
}

func sessionLine(s mesh.Session) string {
	if s.Err != nil {
		return fmt.Sprintf("%s (%s): failed: %v", s.Peer, s.Addr, s.Err)
	}

	line := fmt.Sprintf("%s: ok · %d out, %d in", s.Peer, s.Out, s.In)
	if len(s.Problems) > 0 {
		line += " · not taken: " + strings.Join(s.Problems, "; ")
	}

	return line
}

func (a *area) nodeServe() *cobra.Command {
	var stdio bool

	c := &cobra.Command{
		Use:    "serve --stdio",
		Short:  "Answer one session from a peer on stdin/stdout (what a peer's ssh runs)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !stdio {
				return errors.New("only --stdio: a peer runs this over ssh")
			}

			me, err := localnode.Open()
			if err != nil {
				return err
			}

			// stdout is the session: nothing else may write there.
			quiet := a.quiet(a.Err)
			me.Notice = nodeEvent
			me.CrewLines = quiet.crewLinesFrom()
			me.OrgLines = true

			return me.ServeTerminals(cmd.Context(), stdioRW{cmd.InOrStdin(), cmd.OutOrStdout()},
				quiet.deliverFrom(), time.Now, quiet.services(), mesh.Exec{})
		},
	}

	c.Flags().BoolVar(&stdio, "stdio", false, "the session is on stdin/stdout")

	return c
}

type stdioRW struct {
	io.Reader
	io.Writer
}

func init() { commands.Add(cli.GroupSetup, build((*area).tellCommand)) }

func (a *area) tellCommand() *cobra.Command {
	var reportKey, reportTask, file string
	var status, onPurpose bool
	c := &cobra.Command{
		Use:   "tell [--queue] <node>[/<crew>] <text...>",
		Short: "Old name of zmina send <node>/<crew>; with --report-key, a publication report to another crew's dispatcher",
		// An old name: zmina send <node>/<crew> sends its plain line. Its report form has no new name yet.
		Hidden: true,
		Args:   cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if reportKey != "" {
				return a.tellReport(cmd, args, reportKey, reportTask, file, status)
			}
			if len(args) < 2 || file != "" || reportTask != "" || status {
				return fmt.Errorf("plain tell needs text; --file/--task/--status require --report-key")
			}

			// A role, not a crew: written to as send writes to it, carried to the node its seat is on, never left to a dispatcher.
			if a.tellNamesRole(args[0]) {
				a.OldNameNotice(cmd, "send")

				return a.tellAsSend(cmd, args, onPurpose)
			}

			to, err := mesh.ParseAddress(args[0])
			if err != nil {
				return err
			}

			err = a.tellLine(cmd, to, args[1:], onPurpose, "zmina tell")
			a.OldNameNotice(cmd, "send")

			return err
		},
	}
	c.Flags().StringVar(&reportKey, "report-key", "", "send a publication report with stable logical identity (requires reports_v2)")
	c.Flags().StringVar(&reportTask, "task", "", "related source task; include its latest result/checkpoint reference")
	c.Flags().StringVar(&file, "file", "", "typed report body file, preserving formatting")
	c.Flags().BoolVar(&status, "status", false, "allow this status revision to explicitly supersede the preceding status")
	c.Flags().BoolVar(&onPurpose, "queue", false, "queue the line even though the crew is not running: it waits until someone starts it")
	return c

}

// tellNamesRole says whether tell's address names a role rather than a crew's dispatcher: <node>/<crew>/<role>, <crew>/<role>
// whose head is this crew or a crew of its organization and no node this one knows, or a role of this crew that is no node's
// name. Any other address is a crew's, as before: a node not in the address book is refused as one.
func (a *area) tellNamesRole(arg string) bool {
	// Not a node: no node's name to tell a crew's address from, so only the three-part address is a role, as before.
	me, err := localnode.Open()
	if err != nil {
		return strings.Count(arg, "/") >= 2
	}

	peers, _ := me.Peers()
	known := func(name string) bool {
		return name == me.Name || slices.ContainsFunc(peers, func(p mesh.Peer) bool { return p.Name == name })
	}

	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return strings.Count(arg, "/") >= 2
	}

	switch strings.Count(arg, "/") {
	case 0:
		base, _, _ := strings.Cut(cr.Canonical(arg), "#")

		return cr.Roles[base] != nil && !known(arg)
	case 1:
		head, _, _ := strings.Cut(arg, "/")

		return !known(head) && (head == a.CrewKey() || orgops.OrgCrew(me, cr, head))
	}

	return true
}

// tellAsSend runs zmina send for tell's role address, with tell's --queue.
func (a *area) tellAsSend(cmd *cobra.Command, args []string, onPurpose bool) error {
	send := a.sendCommand()
	send.SetContext(cmd.Context())
	send.SetOut(cmd.OutOrStdout())
	send.SetErr(cmd.ErrOrStderr())

	if onPurpose {
		if err := send.ParseFlags([]string{"--queue"}); err != nil {
			return err
		}
	}

	return send.RunE(send, args)
}

// tellLine sends one line to the dispatcher of the crew to names, on this node or another: zmina send <node>/<crew> and its
// old name zmina tell. what names the command for a refusal.
func (a *area) tellLine(cmd *cobra.Command, to mesh.Address, words []string, onPurpose bool, what string) error {
	me, err := localnode.Open()
	if err != nil {
		return err
	}

	if err := crewline.KnownNode(me, to, what); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	if err := a.tellAllowed(me, to, what); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	body := strings.Join(strings.Fields(strings.Join(words, " ")), " ")
	from := mesh.Address{Node: me.Name, Crew: a.CrewKey()}

	if !crewline.OwnCrew(a.CrewPath(), me, to) {
		a.sayContent(body, to)
	}

	// Told before anything is queued: a line for a crew that is not running would only look delivered.
	reached := a.freshStanding(cmd.Context(), me, to)

	if h, at, ok := crewStanding(me, to); ok && !h.Running() && !onPurpose {
		cmd.SilenceUsage = true

		return fmt.Errorf("%s. To queue it on purpose: zmina send --queue %s <text>", notRunning(to, h, at), to)
	}

	if to.Node == me.Name {
		id, err := inbox.NewID()
		if err != nil {
			return err
		}

		// Kept before it goes, so its receipts have a record to land on.
		receipts, err := recordTellOut(from, to, id, body, time.Now())
		if err != nil {
			return err
		}

		stored, err := a.deliverHere(to.Crew, from, id, body)
		if err != nil {
			return err
		}

		fmt.Fprintf(a.Out, "queued for %s's dispatcher%s\n", to, storedAs(stored, ""))
		a.sayWaits(me, to)

		if receipts {
			// The receipt for the queued stage is in the outbox: take it in now.
			if err := a.pumpLocalReports(); err != nil {
				fmt.Fprintln(a.Err, "zmina: warning:", err)
			}

			fmt.Fprint(a.Out, a.tellHint(from, id))
		}

		return nil
	}

	// What the far node takes, as it told in its last hello; an older zmina tells nothing and takes less.
	peer := peercli.PeerOf(me, to.Node)
	if len(body) > peer.Takes() {
		return fmt.Errorf("%d bytes: %s takes at most %d%s", len(body), to.Node, peer.Takes(), peercli.OlderPeer(peer))
	}

	e, err := me.NewEnvelope(from.Crew, to, body, time.Now())
	if err != nil {
		return err
	}

	long := isLong(body)

	// Kept before it goes, so its receipts have a record to land on.
	receipts, err := recordTellOut(from, to, e.ID, body, time.Now())
	if err != nil {
		return err
	}

	if err := me.Queue(e); err != nil {
		return err
	}

	// Hand it over now, beside a round the ticker may hold open (a second copy is taken once); the ticker
	// tries again within seconds otherwise.
	var ss []mesh.Session
	if reached {
		me.CrewLines = a.crewLinesFrom()
		me.OrgLines = true
		ss = me.Sync(cmd.Context(), mesh.Exec{}, []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(),
			to.Node, peerTimeout, 0, time.Now)
	}

	// The hello just now told what the peer is; a long line is stored whole only by a zmina that says so.
	peer = peercli.PeerOf(me, to.Node)

	tail := ""
	if long {
		tail = storedAs(mesh.InboxID(e.ID), to.Node)
		if !peer.StoresLong() {
			tail = fmt.Sprintf(" — but %s does not say it stores long lines (an older zmina, or not met "+
				"directly): it may type the first %d characters only; update zmina there", to.Node, remoteMax)
		}
	}

	// The far node sends receipts (it said so in a signed hello): where the line is, and where to look later.
	hint := ""
	if receipts && peer.TellReceipts {
		hint = a.tellHint(from, e.ID)
	}

	for _, s := range ss {
		if s.Err == nil && !Queued(me, e.ID) {
			fmt.Fprintf(a.Out, "handed over to %s: it waits for that dispatcher%s\n%s", to, tail, hint)
			a.sayWaits(me, to)

			return nil
		}
	}

	fmt.Fprintf(a.Out, "queued for %s: it goes with the next sync (the ticker, every minute) — zmina node ls%s\n%s",
		to, tail, hint)
	a.sayWaits(me, to)

	return nil
}

// nodeDrop takes envelopes out of the outbox by hand: a line for a node that is gone, or was never one.
func (a *area) nodeDrop() *cobra.Command {
	var to string

	c := &cobra.Command{
		Use:   "drop <envelope id>... | --to <node>",
		Short: "Take lines that wait to leave out of the outbox (ids from zmina node ls; --to: every line for that node); kept under dropped/",
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 0) == (to == "") {
				return errors.New("name the envelopes (their ids are in zmina node ls) or --to <node>, not both")
			}

			me, err := localnode.Open()
			if err != nil {
				return err
			}

			out, err := me.Outbox()
			if err != nil {
				return err
			}

			var picked []mesh.Envelope

			for _, e := range out {
				if slices.Contains(args, e.ID) || (to != "" && e.Dest() == to) {
					picked = append(picked, e)
				}
			}

			for _, id := range args {
				if !slices.ContainsFunc(picked, func(e mesh.Envelope) bool { return e.ID == id }) {
					return fmt.Errorf("no envelope %s in the outbox (zmina node ls shows what waits)", id)
				}
			}

			if len(picked) == 0 {
				return fmt.Errorf("nothing waits for %s (zmina node ls shows what waits)", to)
			}

			// The outbox is the node's, every crew's lines in it: the owner drops any, a dispatcher its own crew's. Who
			// acts is asked as for anything only the owner does (ownerHand fails closed); short of that, only a role the
			// environment or the state names positively, never a guess where the state does not read.
			by := "hand"

			if refused := a.OwnerHand("zmina node drop of any line"); refused != nil {
				who := os.Getenv("ZMINA_ROLE")
				if who == "" {
					if err := a.ReadState(func(s *shift.Shift) error { who = s.By; return nil }); err != nil {
						cmd.SilenceUsage = true

						return refused
					}
				}

				cr, err := crew.Load(a.CrewPath())
				if err != nil {
					cmd.SilenceUsage = true

					return refused
				}

				own := me.Name + "/" + a.CrewKey()

				for _, e := range picked {
					if who == "" || who != cr.Dispatcher || e.From != own {
						cmd.SilenceUsage = true

						return fmt.Errorf("node drop %s: the owner drops any line, a crew's dispatcher the lines its crew wrote; "+
							"this one is from %s and you are %s", e.ID, e.From, who)
					}
				}

				by = who
			}

			for _, e := range picked {
				if _, err := me.Drop(e.ID); err != nil {
					return err
				}

				nodeEvent("outbox-dropped", fmt.Sprintf("%s: %s → %s, written %s, by %s", e.ID, e.From, e.To, e.At, by))
				fmt.Fprintf(a.Out, "dropped %s: %s → %s, since %s: %s\n", e.ID, e.From, e.To, ago(e.At, time.Now()), txt.Clip(e.Body, 60))
			}

			fmt.Fprintf(a.Out, "kept under %s; a line dropped by mistake goes back by moving its file to outbox/. "+
				"A round that was running may still have handed one over\n", filepath.Join(localnode.MeshDir(), "dropped"))

			return nil
		},
	}

	c.Flags().StringVar(&to, "to", "", "drop every line that waits for this node")

	return c
}

// sayWaits follows a line queued on purpose for a crew that is not running: what the sender reads last is that nobody
// has it yet.
func (a *area) sayWaits(me *mesh.Node, to mesh.Address) {
	if h, _, ok := crewStanding(me, to); ok && !h.Running() {
		fmt.Fprintf(a.Out, "%s is not running (%s): the line waits until someone starts it\n", to, h.Why())
	}
}

// crewFiles maps each crew of this node to its file; of two with one name (a crew dir named default) the one
// localCrew takes.
func crewFiles() map[string]string {
	out := map[string]string{}
	for _, c := range localnode.LocalCrews("") {
		if _, ok := out[c.Key]; !ok {
			out[c.Key] = c.Path
		}
	}

	return out
}

// crewDispatchers maps each crew of this node to its dispatcher's session name; a crew file that does not load is
// left out.
func crewDispatchers() map[string]string {
	out := map[string]string{}

	for _, c := range localnode.LocalCrews("") {
		cr, err := crew.Load(c.Path)
		if err != nil {
			continue
		}

		if r, err := cr.Role(cr.Dispatcher); err == nil && r.Session != "" {
			out[c.Key] = r.Session
		}
	}

	return out
}

// deliverHere queues a line from another crew of this node for one of its crews' dispatcher, wrapped as data like
// a line from another node, under id (a new inbox id when empty): the inbox id of a long body, and the line's
// receipt id. It returns the inbox id the whole text went to, empty when it was short enough to type.
func (a *area) deliverHere(key string, from mesh.Address, id, body string) (string, error) {
	c, err := localnode.LocalCrew(key)
	if err != nil {
		return "", err
	}

	if id == "" {
		if id, err = inbox.NewID(); err != nil {
			return "", err
		}
	}

	return a.noteRemote(c, from, id, id, body, time.Now())
}

// noteRemote queues a line from another crew for the crew's dispatcher: typed whole when it fits, else stored whole
// in the crew's inbox under id and typed as its head and the id (remoteText). sent is when its writer sent it: the
// typed line says so, and how late it comes (shift.Lateness). The line's stages go under message.TellMarker(tellID)
// for its receipts (recordTellIn). It returns the id when it stored it.
func (a *area) noteRemote(c usage.Crew, from mesh.Address, id, tellID, body string, sent time.Time) (string, error) {
	text, long := remoteText(body, id)

	// Not a node: nobody to send a receipt to.
	me, _ := localnode.Open()

	err := a.Aimed(c.Path).WithState(func(s *shift.Shift) error {
		if long {
			if err := s.Inbox.Put(inbox.Entry{ID: id, From: remoteSource(from), Remote: true, Body: body}); err != nil {
				return err
			}
		}

		note, sigID, _, err := s.NoteSentAs(remoteSource(from), text, sent)
		if err != nil {
			return err
		}

		// The line is queued: a receipt record that fails to write must not fail its delivery (it would come again).
		if me != nil {
			here := mesh.Address{Node: me.Name, Crew: c.Key}
			if err := recordTellIn(s, from, here, tellID, note, sigID, sent); err != nil && s.Warn != nil {
				s.Warn(fmt.Errorf("receipt record for %s: %w", tellID, err))
			}
		}

		s.Deliver()

		return nil
	})

	// The queued stage is committed now: queue its receipt at once, so the sender's pull in this session takes it.
	if err == nil && me != nil {
		_ = a.Aimed(c.Path).WithState(a.reconcileMessages)
	}

	if err != nil || !long {
		return "", err
	}

	return id, nil
}

func storedAs(id, node string) string {
	switch {
	case id == "":
		return ""
	case node == "":
		return " (long: stored as " + id + ")"
	}

	return " (long: stored as " + id + " on " + node + ")"
}

// deliverFrom is how lines from other nodes reach this node's crews: every dispatcher of the same owner may reach
// every dispatcher, only a crew's dispatcher (an address names a node and a crew, never a role), and only as a
// note — never a task, a start or a change — wrapped as data (remoteSource, remoteText). A line too long to type is
// stored whole under the id its sender can work out (mesh.InboxID).
func (a *area) deliverFrom() mesh.Deliver {
	return func(key, from, id, body string, sent time.Time) error {
		src, err := mesh.ParseAddress(from)
		if err != nil {
			return fmt.Errorf("%w: %v", mesh.ErrRefused, err)
		}

		c, err := localnode.LocalCrew(key)
		if err != nil {
			return fmt.Errorf("%w: %v", mesh.ErrRefused, err)
		}

		if handled, e := a.deliverReport(c, src, id, body, sent); handled {
			return e
		}
		_, err = a.noteRemote(c, src, mesh.InboxID(id), id, body, sent)

		return err
	}
}

// remoteSource and remoteText are how a line from another crew is queued (shift.RemoteRule): a source no local
// watch or role is named, and the body quoted after a wrapper it cannot forge.
func remoteSource(from mesh.Address) string { return "remote " + from.String() }

// remoteText is the note a body is typed as: whole when it fits remoteMax, else its head and, after the closing
// quote — where the body cannot reach, quoteSafe having taken every quote mark out of it — where the whole text is.
// long reports the second case: the caller stores the body under id.
func remoteText(body, id string) (text string, long bool) {
	safe := strings.Join(strings.Fields(peercli.QuoteSafe(body)), " ")
	if !isLong(body) {
		return peercli.RemoteWrap + "«" + safe + "»", false
	}

	r := []rune(safe)
	head := remoteMax - remoteTail

	return fmt.Sprintf("%s«%s…» (+%d chars, full: zmina lines show %s)", peercli.RemoteWrap, string(r[:head]), len(r)-head, id),
		true
}

// isLong reports a body too long to type whole.
func isLong(body string) bool {
	return len([]rune(strings.Join(strings.Fields(peercli.QuoteSafe(body)), " "))) > remoteMax
}

// remoteMax is the longest remote body typed, in characters: the wrapper and it stay under shift's note cap.
// remoteTail is the room the pointer after a long body's head takes.
const (
	remoteMax  = 900
	remoteTail = 64
)

// meshTick is the ticker's part: a sync round at most every syncEvery, by whichever crew's ticker gets there first.
// It prints what moved and a peer's failure when it is new.
func (a *area) meshTick() {
	me, err := localnode.Open()
	if errors.Is(err, mesh.ErrNoNode) {
		return
	}

	if err != nil {
		a.PrintTick([]string{"mesh: " + err.Error()})

		return
	}

	if err := a.pumpLocalReports(); err != nil {
		a.PrintTick([]string{"mesh local reports: " + err.Error()})
	}

	a.certBeat(me, time.Now())

	if time.Since(me.LastSync()) < syncEvery {
		return
	}

	release, ok := me.TrySync()
	if !ok {
		return
	}
	defer release()

	me.MarkSync()

	before, _ := me.Peers()

	ctx, cancel := context.WithTimeout(context.Background(), peerTimeout+syncHold+5*time.Second)
	defer cancel()

	var lines []string

	me.CrewLines = a.crewLinesFrom()
	me.OrgLines = true
	// A peer that has no address of this node keeps its live calls (a hop of a role to here) for this call-in.
	me.Answer = a.answerServices()

	for _, s := range me.Sync(ctx, a.MeshTransport(), []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(), "",
		peerTimeout, syncHold, time.Now) {
		was := slices.IndexFunc(before, func(p mesh.Peer) bool { return p.Name == s.Peer })

		switch {
		case s.Err != nil && (was < 0 || before[was].Err != s.Err.Error()):
			lines = append(lines, "mesh: "+sessionLine(s))
		case s.Err == nil && (s.In+s.Out+len(s.Problems) > 0 || (was >= 0 && before[was].Err != "")):
			lines = append(lines, "mesh: "+sessionLine(s))
		}
	}

	a.PrintTick(lines)
}

// peerCertNote is what a peer's line adds about its certificate: only what needs a hand — a revoked key, an expiry that
// is near or past. A peer that is fine, or has no expiry yet, says nothing here.
func peerCertNote(p mesh.Peer, now time.Time, revoked mesh.Revocations) string {
	if p.Cert == nil {
		return ""
	}

	if revoked.Has(p.Cert.Key) {
		return " · key revoked"
	}

	switch state, at := p.Cert.State(now); state {
	case mesh.CertExpiring:
		return " · certificate expires " + at.UTC().Format(time.DateOnly) + " (" + peercli.InDays(at, now) + ")"
	case mesh.CertExpired:
		return " · certificate expired (zmina node renew " + p.Name + ")"
	}

	return ""
}

// taskWaitRound is the longest round of a task wait's sync with the node its task is on (a variable so a test makes it
// short).
var taskWaitRound = 10 * time.Second

// waitRound is one round of a wait on a task of node: a session with node (or, when this node knows no address of its own for it,
// with each peer that has one, a relay among them carrying for it), at most taskWaitRound long, that takes what node reported and
// hands what is for it, as task new's hand-over does. It takes no sync lock and does not stamp the node's last sync: the ticker's
// own round, paced by that stamp, is neither skipped nor late for the wait. It fails when no session went through, with why.
func (a *area) waitRound(ctx context.Context, me *mesh.Node, node string) error {
	only := node
	if len(peercli.PeerOf(me, node).Addrs) == 0 {
		only = ""
	}

	ctx, cancel := context.WithTimeout(ctx, taskWaitRound)
	defer cancel()

	me.CrewLines = a.crewLinesFrom()
	me.OrgLines = true

	var why []string

	for _, s := range me.Sync(ctx, a.MeshTransport(), []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(), only, taskWaitRound, 0, time.Now) {
		if s.Err == nil {
			return nil
		}

		why = append(why, strings.TrimSpace(s.Peer+": "+s.Err.Error()))
	}

	if len(why) == 0 {
		return fmt.Errorf("no peer with an address to reach %s through", node)
	}

	return errors.New(strings.Join(why, "; "))
}

// tellAlarm queues an alarm's line for another crew's dispatcher, as zmina tell does: at once for a crew on this
// node, signed in the outbox for another node (the mesh round after the beat hands it over).
func (a *area) tellAlarm(to, line string) (string, error) {
	addr, err := mesh.ParseAddress(to)
	if err != nil {
		return "", err
	}

	me, err := localnode.Open()
	if err != nil {
		return "", err
	}

	from := mesh.Address{Node: me.Name, Crew: a.CrewKey()}

	if addr.Node == me.Name {
		if _, err := a.deliverHere(addr.Crew, from, "", line); err != nil {
			return "", err
		}

		return "told " + addr.String(), nil
	}

	if err := crewline.KnownNode(me, addr, "an alarm's line"); err != nil {
		return "", err
	}

	e, err := me.NewEnvelope(from.Crew, addr, line, time.Now())
	if err != nil {
		return "", err
	}

	if err := me.Queue(e); err != nil {
		return "", err
	}

	return "queued for " + addr.String(), nil
}
