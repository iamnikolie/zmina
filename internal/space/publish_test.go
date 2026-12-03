package space

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var webDev = Author{Crew: "web", Node: "alpha", Role: "dev"}

// spaceWith is the space of acme with a copy holding files.
func spaceWith(t *testing.T, files map[string]string) Org {
	t.Helper()

	o := Open(t.TempDir(), "acme")
	require.NoError(t, os.MkdirAll(o.Dir, 0o700))

	for p, body := range files {
		full := filepath.Join(o.View(), filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o400))
	}

	return o
}

func put(p string, body []byte) (Operation, map[string][]byte) {
	return Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionPut, Path: p, SHA256: Sum(body), Size: int64(len(body))}}},
		map[string][]byte{Sum(body): body}
}

func pending(t *testing.T, o Org) []Entry {
	t.Helper()

	l, err := o.Journal().List()
	require.NoError(t, err)

	return l
}

func TestPublishJournalsWithTheCopysBase(t *testing.T) {
	o := spaceWith(t, map[string]string{"web/old.csv": "x"})
	rev := strings.Repeat("c", 40)
	require.NoError(t, os.WriteFile(filepath.Join(o.Dir, "head.json"), []byte(`{"v":1,"rev":"`+rev+`","history":1000}`), 0o600))

	op, blobs := put("web/new.csv", []byte("a,b\n1,2\n"))

	pub, err := o.Publish(webDev, op, blobs, DefaultBudget)
	require.NoError(t, err)
	assert.Equal(t, rev, pub.Entry.Op.BaseRev)
	assert.Equal(t, "web", pub.Entry.Meta.Crew)
	assert.Equal(t, "dev", pub.Entry.Meta.Role)
	assert.Equal(t, int64(1), pub.Before.Live)
	assert.Equal(t, int64(1000), pub.Before.History)
	assert.Greater(t, pub.After.Journal, int64(len("a,b\n1,2\n")))
	assert.Len(t, pending(t, o), 1)
}

func TestPublishRefusesAndWritesNothing(t *testing.T) {
	key := []byte("-----BEGIN " + "OPENSSH PRIVATE KEY-----\nb3Blbn\n")

	cases := map[string]struct {
		op    Operation
		blobs map[string][]byte
		want  string
	}{}

	add := func(name, want string, op Operation, blobs map[string][]byte) {
		cases[name] = struct {
			op    Operation
			blobs map[string][]byte
			want  string
		}{op, blobs, want}
	}

	op, b := put("office/a.csv", []byte("x"))
	add("another crew's shelf", "office's", op, b)
	op, b = put("web/tasks/alpha/T-1.md", []byte("x"))
	add("the task export", "task export", op, b)
	op, b = put("common/tasks/x.md", []byte("x"))
	add("the task export via common", "task export", op, b)
	op, b = put("web/id_ed25519", key)
	add("a private key", "line 1: private key", op, b)
	op, b = put("web/data.zip", []byte("x"))
	add("an archive by name", "archive (zip)", op, b)
	op, b = put("web/report.docx", []byte("PK\x03\x04rest"))
	add("an archive by bytes", "archive (zip)", op, b)
	op, b = put("web/Old.csv", []byte("x"))
	add("a case collision with the copy", "another case", op, b)
	op, b = put("web/pending.CSV", []byte("x"))
	add("a case collision with a publication waiting", "another case", op, b)
	add("a rm of nothing", "not in the space", Operation{V: 1, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionRm, Path: "web/none"}}}, nil)
	add("a mv to an archive name", "archive (tar)", Operation{V: 1, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionMv, From: "web/old.csv", Path: "web/old.tar"}}}, nil)
	add("a mv out of another shelf", "office's", Operation{V: 1, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionMv, From: "office/x", Path: "web/x"}}}, nil)
	op, b = put("web/a", []byte("x"))
	op.Org = "other"
	add("another organization", "not acme", op, b)

	for name, c := range cases {
		o := spaceWith(t, map[string]string{"web/old.csv": "x"})

		first, fb := put("web/pending.csv", []byte("y"))
		_, err := o.Publish(webDev, first, fb, DefaultBudget)
		require.NoError(t, err)

		_, err = o.Publish(webDev, c.op, c.blobs, DefaultBudget)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
		assert.Len(t, pending(t, o), 1, name+": nothing more is journaled")
	}
}

func TestPublishRefusesAKeyWithoutItsValue(t *testing.T) {
	o := spaceWith(t, nil)
	body := []byte("notes\n-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA7\n")

	op, b := put("web/notes.md", body)
	_, err := o.Publish(webDev, op, b, DefaultBudget)

	var se *ScanError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "web/notes.md: line 2: private key: nothing is published (a key, a token or a password stays out of the space; the scan names the rule and the line, never the value)", err.Error())
	assert.NotContains(t, err.Error(), "MIIE")
}

func TestPublishStopsAtTheBudget(t *testing.T) {
	const budget = 64 << 20

	usable := Usable(budget)
	o := spaceWith(t, nil)
	require.NoError(t, os.WriteFile(filepath.Join(o.Dir, "head.json"), []byte(`{"v":1,"history":`+itoa(usable-4096)+`}`), 0o600))

	op, b := put("web/small", make([]byte, 100))
	pub, err := o.Publish(webDev, op, b, budget)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, pub.After.Percent(budget), 99)

	op, b = put("web/big", make([]byte, 4096))
	_, err = o.Publish(webDev, op, b, budget)

	var qe *QuotaError
	require.ErrorAs(t, err, &qe, "the publication that would pass the budget is refused")
	assert.Len(t, pending(t, o), 1)
}

func TestNoticeIsMarkedOnce(t *testing.T) {
	o := spaceWith(t, nil)

	assert.False(t, o.Noticed())

	marked, err := o.Notice("80%")
	require.NoError(t, err)
	assert.True(t, marked)

	marked, err = o.Notice("81%")
	require.NoError(t, err)
	assert.False(t, marked, "told once")

	require.NoError(t, o.Unnotice())
	assert.False(t, o.Noticed())
}

func TestReadSourceTakesRegularFilesOnly(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.csv")
	require.NoError(t, os.WriteFile(file, []byte("a"), 0o600))

	b, err := ReadSource(file)
	require.NoError(t, err)
	assert.Equal(t, []byte("a"), b)

	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(file, link))
	_, err = ReadSource(link)
	assert.ErrorContains(t, err, "symbolic link")

	_, err = ReadSource(dir)
	assert.ErrorContains(t, err, "folder")

	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	_, err = ReadSource(fifo)
	assert.ErrorContains(t, err, "not a regular file")

	_, err = ReadSource("/dev/null")
	assert.ErrorContains(t, err, "not a regular file")

	big := filepath.Join(dir, "big")
	require.NoError(t, os.WriteFile(big, make([]byte, MaxFile+1), 0o600))
	_, err = ReadSource(big)
	require.ErrorIs(t, err, ErrTooBig)
	assert.Contains(t, err.Error(), "ask the role next to it")

	edge := filepath.Join(dir, "edge")
	require.NoError(t, os.WriteFile(edge, make([]byte, MaxFile), 0o600))
	_, err = ReadSource(edge)
	assert.NoError(t, err, "20 MiB is taken")
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// The budget admits a publication by all the journal writes for it, its operation and meta included, and by what
// landing it adds beside them (the copy's growth, the history's copy of its content): one that fills the usable part
// exactly is taken, one byte more is refused, and a rm with no content counts too.
func TestPublishAdmitsByTheWholeFootprint(t *testing.T) {
	const budget = 64 << 20

	usable := Usable(budget)
	at := now().Truncate(time.Second)

	defer func(prev func() time.Time) { now = prev }(now)

	now = func() time.Time { return at }

	for _, c := range []struct {
		name  string
		slack int64
		ok    bool
	}{{"exactly full", 0, true}, {"one byte over", 1, false}} {
		o := spaceWith(t, map[string]string{"web/old.csv": "x"})

		op, b := put("web/one", []byte("1"))
		op.BaseRev = ""

		need, err := Footprint(op, Meta{Crew: "web", Node: "alpha", Role: "dev", Created: at}, b)
		require.NoError(t, err)
		require.Greater(t, need, int64(1), "the footprint is more than the payload")

		// The copy's one byte, the footprint, the landing's growth (one byte more in the copy, one in the history), and
		// c.slack past the edge.
		const landing = 2

		history := usable - 1 - need - landing + c.slack
		require.NoError(t, os.WriteFile(filepath.Join(o.Dir, "head.json"), []byte(`{"v":1,"history":`+itoa(history)+`}`), 0o600))

		pub, err := o.Publish(webDev, op, b, budget)
		if !c.ok {
			var qe *QuotaError
			require.ErrorAs(t, err, &qe, c.name)

			assert.Empty(t, journalLeft(t, o), c.name+": nothing half-written stays in the journal")

			continue
		}

		require.NoError(t, err, c.name)
		assert.Equal(t, usable-landing, pub.After.Total(), c.name+": the footprint is what the journal took, the rest waits for the landing")
	}

	// A rm carries no content, and still takes journal room.
	o := spaceWith(t, map[string]string{"web/old.csv": "x"})
	require.NoError(t, os.WriteFile(filepath.Join(o.Dir, "head.json"), []byte(`{"v":1,"history":`+itoa(usable-1)+`}`), 0o600))

	_, err := o.Publish(webDev, Operation{V: 1, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionRm, Path: "web/old.csv"}}}, nil, budget)

	var qe *QuotaError
	require.ErrorAs(t, err, &qe)

	assert.Empty(t, journalLeft(t, o), "nothing half-written stays in the journal")
}

// journalLeft is every name in o's journal folder, whole entries or not.
func journalLeft(t *testing.T, o Org) []string {
	t.Helper()

	names, err := os.ReadDir(o.Journal().Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	require.NoError(t, err)

	var out []string
	for _, n := range names {
		out = append(out, n.Name())
	}

	return out
}
