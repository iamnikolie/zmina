package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// The spool is how an event gets from zmina to the hub, and it is the hub's outbox: the plugin puts each line it is told
// in a file of its own, in the crew's plugins/<name>.d/spool, and exits; the hub takes the files in order, does what each
// says, and removes a file only once that is done (a send that did not go leaves it for the next pass). A crew on
// another machine has its spool fetched over ssh into the hub's in/<crew>, and is then the same. A file whose line does
// not read as an event, or is not the line its name carries the sum of, is moved, its bytes as they are, to
// quarantine/, never tried again, and the owner is told.

// spoolLineMax is the most of a line the plugin keeps (zmina's events are far smaller).
const spoolLineMax = 1 << 20

// spoolNameRe is a spool file's name: when it was put there (to order them) and the sum of its line.
var spoolNameRe = regexp.MustCompile(`^[0-9]{20}-[0-9a-f]{16}\.json$`)

// spoolDir is where the plugin of name puts the events of the crew whose file is crew.
func spoolDir(crew, name string) string {
	return filepath.Join(filepath.Dir(crew), "plugins", name+".d", "spool")
}

// spoolPut keeps one line in dir. The same line told again while the first is still there is kept once (zmina's
// delivery is at least once, the line the same).
func spoolPut(dir string, line []byte, now time.Time) error {
	sum := sha256.Sum256(line)
	tag := hex.EncodeToString(sum[:8])

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	if have, _ := filepath.Glob(filepath.Join(dir, "*-"+tag+".json")); len(have) > 0 {
		return nil
	}

	name := fmt.Sprintf("%020d-%s.json", now.UnixNano(), tag)

	return writeFile(filepath.Join(dir, name), line)
}

// spoolList is the files of dir in the order they were put there.
func spoolList(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if missing(err) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var names []string

	for _, e := range ents {
		if e.Type().IsRegular() && spoolNameRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}

	slices.Sort(names)

	return names, nil
}

// readPlugin reads the one line zmina gives the plugin on stdin.
func readPlugin(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, spoolLineMax+1))
	if err != nil {
		return nil, err
	}

	if len(data) > spoolLineMax {
		return nil, errors.New("the event is over 1 MiB")
	}

	if len(data) == 0 {
		return nil, errors.New("no event on stdin")
	}

	if data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}

	return data, nil
}

// nameFits says whether data is the line spool file name was made for: the name carries the sum of its line (spoolPut).
func nameFits(name string, data []byte) bool {
	if !spoolNameRe.MatchString(name) {
		return false
	}

	sum := sha256.Sum256(data)

	return name[21:37] == hex.EncodeToString(sum[:8])
}

// quarantine moves a spool file the hub cannot read to the hub's quarantine/, its bytes as they are, and returns where.
// It never goes over a file there: the same name quarantined again is kept beside the first.
func (h *hub) quarantine(label, path string) (string, error) {
	dir := filepath.Join(h.State, "quarantine")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	dst, err := freeName(dir, key(label, "spool")+"-"+filepath.Base(path))
	if err != nil {
		return "", err
	}

	if err := os.Rename(path, dst); err == nil {
		syncDir(dir)

		return dst, nil
	}

	// Another file system: copy, then remove.
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}

	if err := writeFile(dst, data); err != nil {
		return "", err
	}

	return dst, os.Remove(path)
}

// quarantineBytes keeps data, a spool file named name that never was one here, in quarantine/, and returns where.
func (h *hub) quarantineBytes(label, name string, data []byte) (string, error) {
	dir := filepath.Join(h.State, "quarantine")

	dst, err := freeName(dir, key(label, "spool")+"-"+name)
	if err != nil {
		return "", err
	}

	return dst, writeFile(dst, data)
}

// freeName is base in dir, or base with a number after it when that is taken: a name no file has.
func freeName(dir, base string) (string, error) {
	for i := 1; i < 1000; i++ {
		p := filepath.Join(dir, base)
		if i > 1 {
			p += "." + strconv.Itoa(i)
		}

		if _, err := os.Lstat(p); missing(err) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}

	return "", fmt.Errorf("%s: a thousand files of that name in %s", base, dir)
}

// quarantined counts the files in quarantine/.
func (h *hub) quarantined() int {
	ents, _ := os.ReadDir(filepath.Join(h.State, "quarantine"))

	n := 0

	for _, e := range ents {
		if e.Type().IsRegular() {
			n++
		}
	}

	return n
}

// inDir is where the spool of a crew the hub fetches over ssh is kept on this machine.
func (h *hub) inDir(label string) string { return filepath.Join(h.State, "in", key(label, "in")) }

// takenDir holds the receipt of a remote file once it is taken (done, or quarantined as it came): the bytes taken, under
// its name, until the remote spool no longer has it. A fetch that brings the same bytes again, after an ack that did not
// go, is acked, not taken twice.
func (h *hub) takenDir(label string) string { return filepath.Join(h.inDir(label), "taken") }

// crewSpool is the spool the hub takes a crew's events from.
func (h *hub) crewSpool(cc CrewConf) string {
	if len(cc.SSH) > 0 {
		return h.inDir(cc.Label)
	}

	return spoolDir(cc.Crew, h.Name)
}
