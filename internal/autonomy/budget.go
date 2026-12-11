// Package autonomy accounts for autonomous task admissions and external
// operations against one daily allowance shared by the crew on this node.
package autonomy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

type Charge struct {
	At   time.Time `json:"at"`
	By   string    `json:"by"`
	Unit string    `json:"unit"`
}

type Day struct {
	Date    string   `json:"date"`
	Charges []Charge `json:"charges"`
}

func name(root, date string) string { return filepath.Join(root, "autonomy", date+".json") }

// Read uses the crew-local civil day. A bad ledger cannot replenish a budget.
func Read(root string, now time.Time) (Day, error) {
	date := now.Format(time.DateOnly)
	data, err := os.ReadFile(name(root, date))
	if errors.Is(err, os.ErrNotExist) {
		return Day{Date: date}, nil
	}
	if err != nil {
		return Day{}, err
	}
	var d Day
	if err = json.Unmarshal(data, &d); err != nil {
		return Day{}, fmt.Errorf("read autonomy ledger: %w", err)
	}
	if d.Date != date || len(d.Charges) == 0 {
		return Day{}, errors.New("invalid autonomy day")
	}
	seen := map[string]bool{}
	for _, v := range d.Charges {
		if v.At.IsZero() || v.At.Format(time.DateOnly) != date || v.Unit == "" || v.By == "" || seen[v.Unit] {
			return Day{}, errors.New("invalid autonomy charge")
		}
		seen[v.Unit] = true
	}
	return d, nil
}

// Reserve runs under the crew lock before admission. An interrupted write
// may consume a slot conservatively, but retrying the same unit is free.
func Reserve(root string, limit int, c Charge) error {
	if limit == 0 {
		return nil
	}
	if c.At.IsZero() || c.By == "" || c.Unit == "" {
		return errors.New("need a dated autonomy unit and actor")
	}
	d, err := Read(root, c.At)
	if err != nil {
		return err
	}
	for _, old := range d.Charges {
		if old.Unit == c.Unit {
			return nil
		}
	}
	if len(d.Charges) >= limit {
		return fmt.Errorf("team autonomy budget exhausted on %s (%d/%d), see zmina autonomy", d.Date, len(d.Charges), limit)
	}
	d.Charges = append(d.Charges, c)
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	dest := name(root, d.Date)
	if err = fsx.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	return fsx.WriteFile(dest, raw, 0600)
}
