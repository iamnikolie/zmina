package coord

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// Terms identify both ends of a particular wait. Offer, signature and receipt
// live in their respective crews, each immutable and independently retryable.
type Terms struct {
	Key              string    `json:"key"`
	Consumer         string    `json:"consumer"`
	Provider         string    `json:"provider"`
	WaitRevision     string    `json:"wait_revision"`
	ProviderIdentity string    `json:"provider_identity"`
	Deliver          string    `json:"deliver"`
	Criterion        string    `json:"criterion"`
	By               time.Time `json:"by"`
}

type Entry struct {
	Version int    `json:"version"`
	Action  string `json:"action"`
	Terms
	Digest   string    `json:"digest"`
	At       time.Time `json:"at"`
	Revision string    `json:"revision,omitempty"`
	Proof    string    `json:"proof,omitempty"`
}

func (e Entry) owner() string {
	p, _ := split(e.Consumer)
	if e.Action == "sign" {
		p, _ = split(e.Provider)
	}
	return p
}

func (e Entry) validate(place string) error {
	a, _ := split(e.Consumer)
	b, _ := split(e.Provider)
	for _, ref := range []string{e.Consumer, e.Provider} {
		if r, ok := Ref(place, ref); !ok || r != ref {
			return fmt.Errorf("invalid agreement reference")
		}
	}
	if e.Version != Format || e.owner() != place || !mesh.ValidName(e.Key) || e.By.IsZero() || e.At.IsZero() || a == b ||
		len(e.WaitRevision) != 64 || len(e.ProviderIdentity) != 64 || e.Digest != sum(e.Terms) {
		return fmt.Errorf("invalid agreement identity or terms")
	}
	words := []string{e.Deliver, e.Criterion}
	switch e.Action {
	case "offer", "sign":
		if e.Proof != "" || e.Revision != "" {
			return fmt.Errorf("unexpected receipt")
		}
	case "accept":
		if len(e.Revision) != 64 {
			return fmt.Errorf("invalid acceptance revision")
		}
		words = append(words, e.Proof)
	default:
		return fmt.Errorf("unknown agreement action")
	}
	for _, w := range words {
		if strings.TrimSpace(w) == "" || len(w) > 2048 || strings.ContainsAny(w, "\r\n\x00") {
			return fmt.Errorf("deliverable, criterion and proof must each be one nonempty line of at most 2048 bytes")
		}
	}
	return nil
}

// One key per consumer place. A provider can sign the same short key
// for different consumers. A retry cannot create a second receipt.
func (e Entry) file() string {
	p, _ := split(e.Consumer)
	return sum([]string{e.Action, p, e.Key}) + ".json"
}

func agreementDir(dir string) (string, error) {
	path := filepath.Join(dir, "agreements")
	fi, err := os.Lstat(path)
	if err == nil {
		if _, e := os.Lstat(filepath.Join(path, "crew.yaml")); e == nil {
			return "", fmt.Errorf("agreement directory belongs to another crew")
		}
	}
	if err == nil && !fi.IsDir() {
		return "", fmt.Errorf("agreements must be a directory, not a link or file")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path, nil
}

func Entries(dir, place string) ([]Entry, error) {
	path, err := agreementDir(dir)
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		if !f.Type().IsRegular() {
			return nil, fmt.Errorf("unexpected agreement file %s", f.Name())
		}
		raw, err := os.ReadFile(filepath.Join(path, f.Name()))
		if err != nil {
			return nil, err
		}
		var entry Entry
		if json.Unmarshal(raw, &entry) != nil || entry.file() != f.Name() || entry.validate(place) != nil {
			return nil, fmt.Errorf("unreadable agreement %s", f.Name())
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// Save runs after checking existing entries again under this crew's state lock.
// The file is the only durable effect. A subsequent retry reads it as committed.
func (e Entry) Save(dir, place string) error {
	if err := e.validate(place); err != nil {
		return err
	}
	path, err := agreementDir(dir)
	if err != nil {
		return err
	}
	if err = fsx.MkdirAll(path, 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	return fsx.CreateFile(filepath.Join(path, e.file()), append(raw, '\n'), 0600)
}

type Action struct {
	Kind, Key, Local, Other, Source, Deliver, Criterion, Digest, Revision, Proof string
	By                                                                           time.Time
}

func (s Scope) find(at, consumer, key, action string) (Entry, bool) {
	for _, e := range s.Snapshots[at].Agreements {
		p, _ := split(e.Consumer)
		if e.Action == action && p == consumer && e.Key == key {
			return e, true
		}
	}
	return Entry{}, false
}

// Plan uses only fresh facts. The caller reads the other place before locking
// the local one. No remote write occurs and neither place holds both locks.
func (s Scope) Plan(a Action, now time.Time) (Entry, bool, error) {
	nope := func(why string) (Entry, bool, error) { return Entry{}, false, errors.New(why) }
	if len(s.Problems) > 0 || a.Other == a.Local {
		return nope("agreement needs two distinct, completely readable crews")
	}
	for _, p := range []string{a.Local, a.Other} {
		snap, ok := s.Snapshots[p]
		if !ok || len(snap.Problems) > 0 || snap.At.Before(now.Add(-Fresh)) || snap.At.After(now.Add(ClockSkew)) {
			return nope("missing or stale agreement ledger")
		}
	}
	consumer, provider := a.Local, a.Other
	if a.Kind == "sign" {
		consumer, provider = provider, consumer
	}
	e, offered := s.find(consumer, consumer, a.Key, "offer")
	if a.Kind == "offer" {
		source, ok := Ref(consumer, a.Source)
		if !ok || strings.Contains(a.Source, "/") {
			return nope("offer names a local waiting task or work")
		}
		if offered {
			if e.Consumer != source || e.Deliver != a.Deliver || e.Criterion != a.Criterion || !e.By.Equal(a.By) {
				return nope("agreement key already has different terms")
			}
		} else {
			wait, ok := s.lookup(source)
			if !ok || wait.Wait == "" {
				return nope("a matching task or work wait is required first")
			}
			dst, ok := s.lookup(wait.Wait)
			if !ok {
				return nope("provider item not found in the selected crew")
			}
			if dst.State == "dropped" || dst.State == "parked" {
				return nope("provider item abandoned or parked")
			}
			if !a.By.After(now) {
				return nope("deadline must be in the future")
			}
			e = Entry{Version: Format, Action: "offer", At: now, Terms: Terms{Key: a.Key, Consumer: source, Provider: wait.Wait, WaitRevision: wait.Revision, ProviderIdentity: dst.Identity, Deliver: a.Deliver, Criterion: a.Criterion, By: a.By.UTC()}}
			e.Digest = sum(e.Terms)
		}
	} else if !offered {
		return nope("consumer has no such offer")
	}
	if p, _ := split(e.Provider); p != provider {
		return nope("provider does not match these terms")
	}
	if a.Kind != "offer" && a.Digest != e.Digest {
		return nope("read the offer first and specify its exact --terms digest")
	}
	if old, ok := s.find(a.Local, consumer, a.Key, a.Kind); ok {
		if old.Digest != e.Digest || old.Revision != a.Revision || old.Proof != a.Proof {
			return nope("existing agreement entry differs")
		}
		return old, false, nil
	}
	if a.Kind != "offer" {
		row := s.status(e, now)
		switch row.Status {
		case "unknown", "changed", "abandoned":
			return nope("agreement unavailable for " + a.Kind + ": " + row.Status)
		}
		if a.Kind == "accept" {
			if row.Status != "ready" || row.Revision != a.Revision {
				return nope("acceptance needs signed terms, a completed delivery and its current --revision")
			}
			e.Revision, e.Proof = a.Revision, a.Proof
		}
	}
	e.Action, e.At = a.Kind, now
	if err := e.validate(a.Local); err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

type Agreement struct {
	Terms
	Digest          string    `json:"digest"`
	Status          string    `json:"status"`
	AcceptedLate    bool      `json:"accepted_late"`
	Overdue         bool      `json:"overdue"`
	Offered         time.Time `json:"offered,omitzero"`
	Signed          time.Time `json:"signed,omitzero"`
	Accepted        time.Time `json:"accepted,omitzero"`
	Revision        string    `json:"revision,omitempty"`
	ReceiptRevision string    `json:"receipt_revision,omitempty"`
	Proof           string    `json:"proof,omitempty"`
}

func (s Scope) status(e Entry, now time.Time) Agreement {
	a, _ := split(e.Consumer)
	b, _ := split(e.Provider)
	r := Agreement{Terms: e.Terms, Digest: e.Digest, Status: "unknown"}
	offer, ok := s.find(a, a, e.Key, "offer")
	if ok && offer.Digest == e.Digest {
		r.Offered = offer.At
	}
	sign, signed := s.find(b, a, e.Key, "sign")
	if signed && sign.Digest == e.Digest {
		r.Signed = sign.At
	}
	receipt, accepted := s.find(a, a, e.Key, "accept")
	if accepted && receipt.Digest == e.Digest {
		r.Accepted, r.ReceiptRevision, r.Proof = receipt.At, receipt.Revision, receipt.Proof
	}
	src, srcOK := s.lookup(e.Consumer)
	dst, dstOK := s.lookup(e.Provider)
	if !srcOK || !dstOK || r.Offered.IsZero() {
		return r
	}
	r.Revision = dst.Revision
	switch {
	case dst.Identity != e.ProviderIdentity || signed && r.Signed.IsZero() || accepted && r.Accepted.IsZero():
		r.Status = "changed"
	case accepted:
		if receipt.Revision != dst.Revision || !signed || dst.State != "done" || dst.reviewBlock() != "" {
			r.Status = "changed"
		} else {
			r.Status = "accepted"
			r.AcceptedLate = r.Accepted.After(e.By)
		}
	case src.Wait != e.Provider || e.WaitRevision != src.Revision:
		r.Status = "changed"
	case dst.State == "dropped" || dst.State == "parked":
		r.Status = "abandoned"
	case !signed:
		r.Status = "proposed"
	case dst.reviewBlock() != "":
		r.Status = dst.reviewBlock()
	case dst.State == "done":
		r.Status = "ready"
	default:
		r.Status = "agreed"
	}
	r.Overdue = now.After(e.By) && (r.Status == "agreed" || r.Status == "ready" || r.Status == "proposed" ||
		r.Status == reviewPending || r.Status == reviewMissing || r.Status == reviewRejected)
	return r
}

func (s Scope) Agreements(now time.Time) []Agreement {
	entries := map[string]Entry{}
	for _, snap := range s.Snapshots {
		for _, e := range snap.Agreements {
			entries[e.Digest] = e
		}
	}
	var rows []Agreement
	for _, e := range entries {
		rows = append(rows, s.status(e, now))
	}
	slices.SortFunc(rows, func(a, b Agreement) int {
		return cmp.Or(cmp.Compare(a.Consumer, b.Consumer), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Digest, b.Digest))
	})
	return rows
}
