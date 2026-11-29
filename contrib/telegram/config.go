package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Config is the hub's one file, written by the owner (config.json). Every key is checked; an unknown key is refused.
type Config struct {
	// OwnerID is the owner's Telegram user id: the only one whose presses and words are taken, in a private chat with the bot.
	OwnerID int64 `json:"owner_id"`
	// TokenFile is the file that holds the bot's token: the owner writes it, mode 0600; the hub reads it and never prints it.
	TokenFile string `json:"token_file"`
	// Name is the plugin's name in the crew files (the --by of every answer). Default telegram.
	Name string `json:"name,omitempty"`
	// State is the directory of the hub's state. Default: state beside this file.
	State string `json:"state,omitempty"`
	// DigestAt was the daily digest's hour. The hub sends no digest: a config that names the key, with any value, null
	// included, is refused. Raw, so that a null is seen as given (a pointer would read it as the key left out).
	DigestAt json.RawMessage `json:"digest_at,omitempty"`
	// Timezone is the IANA zone of the day the decide cap counts. Default: the machine's.
	Timezone string `json:"timezone,omitempty"`
	// DecidePerDay is how many decides go as their own message in a day; the rest are read with /todo. Default 3.
	DecidePerDay *int `json:"decide_per_day,omitempty"`
	// Crews are the crews the hub serves: on this machine (Crew alone) or on another, reached by SSH (the argv that
	// reaches it, to which the hub adds the remote command).
	Crews []CrewConf `json:"crews"`
	// API is the Bot API's base URL (default https://api.telegram.org); tests point it at a fake.
	API string `json:"api,omitempty"`
}

// CrewConf is one crew: Label names it on the phone (node/crew, its last part shown), Crew is its crew file (absolute,
// on the machine that runs it). A crew of another machine, or of another user of this one, is reached by SSH, the argv
// that runs a command there (ssh <host>, or sudo -n -iu <user>), with Bin the hub's binary there (default zmina-telegram
// on its PATH); or by Relay, the node whose machine keeps a line open to the hub (see relay.go). Neither: this machine,
// the hub's own user.
type CrewConf struct {
	Label string   `json:"label"`
	Crew  string   `json:"crew"`
	SSH   []string `json:"ssh,omitempty"`
	Bin   string   `json:"bin,omitempty"`
	Relay string   `json:"relay,omitempty"`
}

var (
	labelRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,19}(/[A-Za-z0-9][A-Za-z0-9._-]{0,19})?$`)
	nameRe   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	apiURLRe = regexp.MustCompile(`^https?://[^\s/]+(/[^\s]*)?$`)
	// shellSafeRe is a word a POSIX shell reads as itself: no quoting, no expansion, no space.
	shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9._/+@,:%=-]+$`)
)

// hub is the config made ready: the defaults filled, the zone loaded, the crews by label.
type hub struct {
	Config
	dir   string
	loc   *time.Location
	cap   int
	crews map[string]CrewConf
	order []string
}

// readConfig reads and checks the config file.
func readConfig(path string) (*hub, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var c Config

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	h, err := prepare(c, filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return h, nil
}

// prepare checks c and fills its defaults; dir is where the config file is.
func prepare(c Config, dir string) (*hub, error) {
	h := &hub{Config: c, dir: dir, crews: map[string]CrewConf{}}

	if len(c.DigestAt) > 0 {
		return nil, errors.New("digest_at: the hub sends no daily digest; remove the key (what waits is read with /todo)")
	}

	if c.OwnerID <= 0 {
		return nil, errors.New("owner_id: the owner's Telegram user id is needed")
	}

	if c.TokenFile == "" || !filepath.IsAbs(c.TokenFile) {
		return nil, errors.New("token_file: an absolute path is needed")
	}

	if h.Name == "" {
		h.Name = "telegram"
	}

	if !nameRe.MatchString(h.Name) {
		return nil, fmt.Errorf("name %q: a plain word, as the crew file's plugin is named", h.Name)
	}

	if h.State == "" {
		h.State = filepath.Join(dir, "state")
	}

	if !filepath.IsAbs(h.State) {
		return nil, errors.New("state: an absolute path is needed")
	}

	h.loc = time.Local

	if c.Timezone != "" {
		loc, err := time.LoadLocation(c.Timezone)
		if err != nil {
			return nil, fmt.Errorf("timezone: %w", err)
		}

		h.loc = loc
	}

	h.cap = 3
	if c.DecidePerDay != nil {
		if *c.DecidePerDay < 0 || *c.DecidePerDay > 50 {
			return nil, errors.New("decide_per_day: 0 to 50")
		}

		h.cap = *c.DecidePerDay
	}

	if h.API == "" {
		h.API = "https://api.telegram.org"
	}

	if !apiURLRe.MatchString(h.API) {
		return nil, fmt.Errorf("api %q: a URL", h.API)
	}

	h.API = strings.TrimRight(h.API, "/")

	if len(c.Crews) == 0 {
		return nil, errors.New("crews: at least one")
	}

	shorts := map[string]bool{}

	for _, cc := range c.Crews {
		if !labelRe.MatchString(cc.Label) {
			return nil, fmt.Errorf("crews: label %q: node/crew of letters, digits, dot, dash, underscore", cc.Label)
		}

		if !filepath.IsAbs(cc.Crew) || filepath.Clean(cc.Crew) != cc.Crew {
			return nil, fmt.Errorf("crews %s: crew: a clean absolute path is needed", cc.Label)
		}

		for _, w := range cc.SSH {
			if w == "" {
				return nil, fmt.Errorf("crews %s: ssh: an empty word", cc.Label)
			}
		}

		if cc.Bin != "" && len(cc.SSH) == 0 {
			return nil, fmt.Errorf("crews %s: bin is for a crew reached by ssh", cc.Label)
		}

		if cc.Relay != "" && (len(cc.SSH) > 0 || cc.Bin != "") {
			return nil, fmt.Errorf("crews %s: relay or ssh, not both", cc.Label)
		}

		if cc.Relay != "" && !nodeRe.MatchString(cc.Relay) {
			return nil, fmt.Errorf("crews %s: relay %q: a node's name (lower case, digits, dash)", cc.Label, cc.Relay)
		}

		// ssh, and sudo -i, join the words of the command into one line for a shell there: every word the hub adds to
		// it is one a shell takes as it is.
		if len(cc.SSH) > 0 {
			for _, w := range []string{cc.Crew, cc.Bin} {
				if w != "" && !shellSafeRe.MatchString(w) {
					return nil, fmt.Errorf("crews %s: %q: a path of letters, digits and ._/+@,:%%=- only, as a shell there takes it whole", cc.Label, w)
				}
			}
		}

		if _, dup := h.crews[cc.Label]; dup {
			return nil, fmt.Errorf("crews: label %q twice", cc.Label)
		}

		short := shortLabel(cc.Label)
		if shorts[short] {
			return nil, fmt.Errorf("crews: two crews would show as %q", short)
		}

		shorts[short] = true
		h.crews[cc.Label] = cc
		h.order = append(h.order, cc.Label)
	}

	return h, nil
}

// shortLabel is what the phone shows of a label: its last part.
func shortLabel(label string) string {
	if i := strings.LastIndexByte(label, '/'); i >= 0 {
		return label[i+1:]
	}

	return label
}

// readToken reads the bot's token from its file: a regular file of the owner's that nobody else can read.
func readToken(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("token_file: %w", err)
	}

	if !fi.Mode().IsRegular() {
		return "", errors.New("token_file: not a regular file")
	}

	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("token_file: mode %#o; it must be 0600 (chmod 600 %s)", fi.Mode().Perm(), path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("token_file: %w", err)
	}

	tok := strings.TrimSpace(string(data))
	if !tokenRe.MatchString(tok) {
		return "", errors.New("token_file: does not hold a bot token (<digits>:<letters>)")
	}

	return tok, nil
}

var tokenRe = regexp.MustCompile(`^[0-9]{5,}:[A-Za-z0-9_-]{20,}$`)
