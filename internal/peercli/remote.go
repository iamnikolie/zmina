package peercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
)

// PeerActTimeout is how long an answer to a peer's item may take: one session there, through its relays if any.
const PeerActTimeout = 30 * time.Second

// FarPlace is how to ask the zmina of p's node about p's crew: its address and the words that pick the crew there, over
// the owner's command line to that node, the one zmina ls <node>/<crew> takes. me is nil when this machine is no node.
// ctx can end the lookup sooner than zmina's own deadline.
func FarPlace(ctx context.Context, me *mesh.Node, p orgops.Place) (mesh.Addr, []string, error) {
	if me == nil {
		return mesh.Addr{}, nil, fmt.Errorf("%s: this machine is no node of the mesh, so no other node is asked", p.Node)
	}

	addr, err := PeerAddr(me, p.Node)
	if err != nil {
		return mesh.Addr{}, nil, err
	}

	sel, err := FarCrewCtx(ctx, addr, mesh.Address{Node: p.Node, Crew: p.Crew})

	return addr, sel, err
}

// FarAskCtx is farAsk whose lookups and asks end with ctx too: a reader in a hurry (a question checked against the owner's
// word) gives a far node less time than zmina's own deadline.
func FarAskCtx(ctx context.Context, me *mesh.Node, p orgops.Place) (ask func(v any, words ...string) error, err error) {
	addr, sel, err := FarPlace(ctx, me, p)
	if err != nil {
		return nil, err
	}

	return func(v any, words ...string) error {
		if err := FarJSON(ctx, addr, append(slices.Clone(sel), words...), v); err != nil {
			return fmt.Errorf("%s: %w", p.Node, err)
		}

		return nil
	}, nil
}

// FarJSON runs the far zmina with words and reads its output as JSON into v; an error is the far side's last word on
// stderr when it said one. parent can end it sooner than zmina's own deadline.
func FarJSON(parent context.Context, addr mesh.Addr, words []string, v any) error {
	ctx, cancel := context.WithTimeout(parent, RemoteLookup)
	defer cancel()

	c, err := mesh.OwnerCommand(ctx, addr, false, words...)
	if err != nil {
		return err
	}

	var errb bytes.Buffer
	c.Stderr = &errb

	out, err := c.Output()
	if err != nil {
		if lines := strings.Split(strings.TrimSpace(DropOldNameNotices(errb.String())), "\n"); lines[len(lines)-1] != "" {
			last := lines[len(lines)-1]
			if strings.Contains(last, "unknown flag") || strings.Contains(last, "unknown command") {
				last += " (a zmina there older than this one?)"
			}

			return fmt.Errorf("zmina %s: %s", strings.Join(words, " "), last)
		}

		return fmt.Errorf("zmina %s: %w", strings.Join(words, " "), err)
	}

	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("zmina %s: its output does not read: %w", strings.Join(words, " "), err)
	}

	return nil
}

// RemoteLookup is how long the check of a far crew may take.
const RemoteLookup = 30 * time.Second

// PeerAddr is the address this node reaches a peer at, or why there is none.
func PeerAddr(me *mesh.Node, name string) (mesh.Addr, error) {
	peers, err := me.Peers()
	if err != nil {
		return mesh.Addr{}, err
	}

	i := slices.IndexFunc(peers, func(p mesh.Peer) bool { return p.Name == name })
	if i < 0 {
		names := []string{me.Name}
		for _, p := range peers {
			names = append(names, p.Name)
		}

		return mesh.Addr{}, fmt.Errorf("no node %q (nodes: %s; zmina node ls)", name, strings.Join(names, ", "))
	}

	p := peers[i]
	for _, ad := range p.Addrs {
		if f := strings.Fields(ad.Cmd); slices.ContainsFunc(f, PicksCrew) {
			return mesh.Addr{}, fmt.Errorf("node %q: its address picks a crew itself (--crew or --config in %q), so no "+
				"crew of it can be named; give it a command line that ends in zmina (zmina node peer add %s --cmd …)",
				name, ad.Cmd, name)
		}
	}

	if len(p.Addrs) == 0 {
		how := "it calls in"
		if len(p.Through) > 0 {
			how = "reached through " + strings.Join(p.Through, ", ")
		}

		return mesh.Addr{}, fmt.Errorf("node %q has no address of its own here (%s): run this on a node that reaches it, "+
			"or zmina attach <role> --node %s --crew-key <crew>", name, how, name)
	}

	return p.Addrs[0], nil
}

// PicksCrew is a word of a command line that selects a crew file.
func PicksCrew(w string) bool {
	return w == "--crew" || w == "--config" || strings.HasPrefix(w, "--crew=") || strings.HasPrefix(w, "--config=")
}

// FarPath is a crew file path the far node reports that may go to its command line as it is.
var FarPath = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)

// FarCrewCtx is farCrew within parent as well as zmina's own deadline for a lookup.
func FarCrewCtx(parent context.Context, addr mesh.Addr, ad mesh.Address) ([]string, error) {
	ctx, cancel := context.WithTimeout(parent, RemoteLookup)
	defer cancel()

	c, err := mesh.OwnerCommand(ctx, addr, false, "node", "ls", "--json")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ad.Node, err)
	}

	var errb bytes.Buffer
	c.Stderr = &errb

	out, err := c.Output()
	if err != nil {
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return nil, fmt.Errorf("%s: %s", ad.Node, msg)
		}

		return nil, fmt.Errorf("%s: %w", ad.Node, err)
	}

	var v struct {
		Crews     []string          `json:"crews"`
		CrewFiles map[string]string `json:"crew_files"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("%s: its zmina node ls --json does not read: %w", ad.Node, err)
	}

	if v.Crews != nil && !slices.Contains(v.Crews, ad.Crew) {
		return nil, fmt.Errorf("no crew %q on node %s (crews: %s)", ad.Crew, ad.Node, strings.Join(v.Crews, ", "))
	}

	if path, ok := v.CrewFiles[ad.Crew]; ok {
		if !FarPath.MatchString(path) {
			return nil, fmt.Errorf("%s: crew %s lives at %q, a path zmina does not send to a command line", ad.Node, ad.Crew, path)
		}

		return []string{"--crew", path}, nil
	}

	if ad.Crew == "default" {
		return nil, fmt.Errorf("%s: its zmina is older than this one and cannot be told its default crew apart from its "+
			"$ZMINA_CREW: update zmina on %s, or name a crew of it (crews: %s)", ad.Node, ad.Node, strings.Join(v.Crews, ", "))
	}

	return []string{"--config", ad.Crew}, nil
}

// RunPeer runs the peer's zmina with args and stdin, and returns what it printed.
func RunPeer(ctx context.Context, addr mesh.Addr, stdin []byte, args ...string) ([]byte, error) {
	c := mesh.Command(ctx, addr, args...)

	var out, errb bytes.Buffer

	c.Stdout, c.Stderr = &out, &errb
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}

	if err := c.Run(); err != nil {
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return nil, fmt.Errorf("%s: %s", addr, msg)
		}

		return nil, fmt.Errorf("%s: %w", addr, err)
	}

	return out.Bytes(), nil
}

// PeerUsageTimeout is how long --all waits for one peer's answer.
const PeerUsageTimeout = 90 * time.Second

func FirstLine(err error) error {
	if err == nil {
		return errors.New("no answer")
	}

	line, _, _ := strings.Cut(err.Error(), "\n")

	return errors.New(line)
}
