package space

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScanFindsKeysTokensAndPasswords(t *testing.T) {
	// The secrets are built from parts, so this file holds none a scanner would take for real.
	cases := map[string]string{
		"-----BEGIN " + "RSA PRIVATE KEY-----":        "private key",
		"-----BEGIN " + "OPENSSH PRIVATE KEY-----":    "private key",
		"-----BEGIN " + "PRIVATE KEY-----":            "private key",
		"-----BEGIN PGP " + "PRIVATE KEY BLOCK-----":  "private key",
		"PuTTY-User-" + "Key-File-3: ssh-ed25519":     "private key",
		"key = AKIA" + "ABCDEFGHIJKLMNOP":             "aws key",
		"gh" + "p_" + strings.Repeat("a", 36):         "github token",
		"glpat" + "-" + strings.Repeat("b", 20):       "gitlab token",
		"sk-" + "ant-" + strings.Repeat("c", 30):      "anthropic key",
		"x sk-" + "proj-" + strings.Repeat("d", 30):   "openai key",
		"xo" + "xb-1234567890-abcdef":                 "slack token",
		"sk_" + "live_" + strings.Repeat("e", 24):     "stripe key",
		"123456789:" + "AA" + strings.Repeat("f", 33): "telegram bot token",
		"AI" + "za" + strings.Repeat("g", 35):         "google key",
		"https://alex:" + "hunter2@example.com/":      "url credentials",
		"DB_PASSWORD=" + "s3cr3tValue":                "password, secret or token assignment",
		`"api_key": "` + "q8w7e6r5t4y3" + `"`:         "password, secret or token assignment",
		"client_secret: " + "Zx9Yw8Vu7T":              "password, secret or token assignment",
		`token := "` + "abcd1234efgh" + `"`:           "password, secret or token assignment",
	}

	// Quoted values are read through their closing quote: spaces, '=' padding and escaped quotes stay in the value.
	assign := "password, secret or token assignment"
	cases[`password = "this is a synthetic `+`passphrase"`] = assign
	cases[`token = "YWJjZGVm`+`Z2hpams="`] = assign
	cases[`secret: 'a b c d e f g h'`] = assign
	cases[`"api_key": "abc\"def`+`ghij"`] = assign
	cases[`password = "unclosed and long enough`] = assign

	for line, rule := range cases {
		got := Scan([]byte("first line\n" + line + "\nlast"))
		if assert.Len(t, got, 1, line) {
			assert.Equal(t, rule, got[0].Rule, line)
			assert.Equal(t, 2, got[0].Line, line)
		}
	}
}

func TestScanLetsOrdinaryTextBe(t *testing.T) {
	for _, line := range []string{
		"alex@example.com wrote from 192.0.2.1",
		"sha256 " + strings.Repeat("ab", 32),
		"password = ${DB_PASSWORD}",
		"password: <your password>",
		"token = os.Getenv(\"TOKEN\")",
		"password = req.Password",
		"max_tokens = 100000000",
		"secret: ********",
		"if token == \"\" {",
		"the token is short = abc",
		"task-force-planning-notes-2026",
		"password: redacted",
		"api_key: xxxxxxxxxxxx",
		`password = ""`,
		`password = "${DB_PASSWORD}"`,
		`password: "<your password>"`,
		`secret = "{{ .Secret }}"`,
		`token = "short"`,
		`api_key = "xxxx xxxx xxxx"`,
	} {
		assert.Empty(t, Scan([]byte(line)), line)
	}
}

// scanLineWhole is scanLine without its hints: every line goes to every pattern.
func scanLineWhole(line []byte) string {
	for _, r := range tokenRules {
		if r.re.Match(line) {
			return r.name
		}
	}

	for _, m := range assignRe.FindAllIndex(line, -1) {
		if secretValue(line[m[1]:]) {
			return "password, secret or token assignment"
		}
	}

	return ""
}

// The hints only skip lines no pattern takes: on each rule's secrets, on every one-byte change of them (a byte gone, a
// case turned, the long s or the Kelvin sign for an s or a k), and on lines of binary noise, the scan with them says
// what the scan of every line by every pattern says.
func TestScanHintsSkipOnlyWhatNoPatternTakes(t *testing.T) {
	// Built from parts, as above.
	lines := []string{
		"-----BEGIN " + "RSA PRIVATE KEY-----", "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----", "PuTTY-User-" + "Key-File-3: x",
		"key = AKIA" + "ABCDEFGHIJKLMNOP", "ASIA" + "ABCDEFGHIJKLMNOP", "gh" + "s_" + strings.Repeat("a", 36),
		"github" + "_pat_" + strings.Repeat("a", 22), "glpat" + "-" + strings.Repeat("b", 20), "sk-" + "ant-" + strings.Repeat("c", 30),
		"x sk-" + "svcacct-" + strings.Repeat("d", 30), "xo" + "xp-1234567890-abcdef", "rk_" + "test_" + strings.Repeat("e", 24),
		"123456789:" + "AA" + strings.Repeat("f", 33), "AI" + "za" + strings.Repeat("g", 35), "np" + "m_" + strings.Repeat("h", 36),
		"ey" + "J" + strings.Repeat("i", 12) + ".eyJ" + strings.Repeat("j", 12) + "." + strings.Repeat("k", 12),
		"https://alex:" + "hunter2@example.com/", "DB_PASSWORD=" + "s3cr3tValue", "db_passwd=" + "s3cr3tValue",
		`"api_key": "` + "q8w7e6r5t4y3" + `"`, "API-KEY: " + "q8w7e6r5t4y3", "apikey=" + "q8w7e6r5t4y3",
		"client_secret: " + "Zx9Yw8Vu7T", `token := "` + "abcd1234efgh" + `"`, "password = ${DB_PASSWORD}", "secret: ********",
	}

	same := func(line []byte) {
		t.Helper()
		assert.Equal(t, scanLineWhole(line), scanLine(line), "%q", line)
	}

	for _, l := range lines {
		same([]byte(l))

		for i := range len(l) {
			same([]byte(l[:i] + l[i+1:]))

			for _, c := range []string{strings.ToUpper(l[i : i+1]), strings.ToLower(l[i : i+1])} {
				same([]byte(l[:i] + c + l[i+1:]))
			}

			switch l[i] {
			case 's', 'S':
				same([]byte(l[:i] + "\u017f" + l[i+1:]))
			case 'k', 'K':
				same([]byte(l[:i] + "\u212a" + l[i+1:]))
			}
		}
	}

	// The pattern takes a long s and a Kelvin sign for a letter; so does the scan.
	assert.NotEmpty(t, Scan([]byte("client_\u017fecret: "+"Zx9Yw8Vu7T")))
	assert.NotEmpty(t, Scan([]byte("to\u212aen = "+"abcd1234efgh")))

	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		b := make([]byte, r.IntN(300))
		for i := range b {
			b[i] = byte(r.UintN(256))
		}

		same(b)
	}
}

func TestScanNamesNoValue(t *testing.T) {
	secret := "hunter2" + "hunter2"
	err := &ScanError{Path: "web/a.env", Findings: Scan([]byte("PASSWORD=" + secret))}

	assert.Contains(t, err.Error(), "web/a.env: line 1: password, secret or token assignment")
	assert.NotContains(t, err.Error(), secret)
}

func TestArchiveByNameAndByBytes(t *testing.T) {
	for name, head := range map[string][]byte{
		"a.zip": nil, "a.TAR": nil, "a.tar.gz": nil, "a.tgz": nil, "a.7z": nil, "a.rar": nil,
		"report.docx": []byte("PK\x03\x04rest"), "data.bin": {0x1f, 0x8b, 8}, "x": []byte("Rar!\x1a\x07\x00"),
		"y": append(make([]byte, 257), []byte("ustar\x0000")...), "z": {'7', 'z', 0xbc, 0xaf, 0x27, 0x1c},
	} {
		_, ok := Archive(name, head)
		assert.True(t, ok, name)
	}

	for name, head := range map[string][]byte{"a.csv": []byte("a,b\n"), "a.pdf": []byte("%PDF-1.7"), "a.png": []byte("\x89PNG")} {
		_, ok := Archive(name, head)
		assert.False(t, ok, name)
	}
}
