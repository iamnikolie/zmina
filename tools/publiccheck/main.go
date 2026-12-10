// Command publiccheck fails when commits not yet pushed would put a live crew's names into this public repository:
// its crew names, node and ssh host names, task ids of its ledgers, hosts and IP addresses, private paths. It reads
// every unpushed commit — each commit's added lines and its message, not only the final tree, since history is
// published too — and takes what is banned from this machine at run time (so the list itself never enters the
// repository):
//
//   - crew names: the directories of ~/.zmina/<name>/crew.yaml (not "default");
//   - node names: ~/.zmina/mesh/node.json and peers.json;
//   - ssh hosts: the Host lines of ~/.ssh/config, wildcards left out;
//   - live task ids: T-<n> of every ledger under ~/.zmina (n >= 10), unless the base tree already has that id;
//   - extra patterns, one extended regular expression a line: $ZMINA_PUBLIC_DENYLIST, else ~/.zmina/public-denylist;
//   - the push denylist the pre-push hook reads, one word or phrase a line, matched as whole words in any case:
//     $ZMINA_PUSH_DENYLIST, else ~/.config/zmina-push-denylist — so a name the hook would refuse is found before the
//     history is tagged, not at the push;
//   - always: IPv4 addresses outside loopback and the documentation ranges, paths under /Users/<name> or
//     /home/<name> other than the neutral alex;
//   - always, in commit messages only: an AI attribution line (attributions), whose commit is to be reworded; the
//     commits listed in attribution-known.txt landed before this rule and are left as they are.
//
// The base is the merge base with origin/main, else main; -base overrides it. Exit 1 lists every finding.
package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type rule struct {
	what string
	re   *regexp.Regexp
	// lower: a short word (three letters at most) with no capital, so its all-caps spelling is another word, an
	// abbreviation (host "gb", the unit "GB"); a longer name in capitals is still the name.
	lower bool
	// glued: a short word (three letters at most) joined by a hyphen to a letter or digit before it is part of a
	// longer word, not the name (n-th, 4-th); a hyphen after it still counts (a crew "ab" in "ab-dev" is named).
	glued bool
	// hint: a word's ASCII spelling in lower case, which every match holds in some case. A line without it is not
	// given to re: hundreds of names over every added line of hundreds of commits took minutes. Empty: re sees all.
	hint string
}

// hintOf is the hint of the rule of word w: none when w is not all ASCII, as (?i) folds other letters too.
func hintOf(w string) string {
	for i := range len(w) {
		if w[i] >= 0x80 {
			return ""
		}
	}

	return strings.ToLower(w)
}

// folded is line with its ASCII capitals in lower case, as a hint is looked for in it. odd: line holds the long s
// (U+017F) or the Kelvin sign (U+212A), which (?i) takes for an s and a k, so no hint says it holds no name.
func folded(line string) (fold string, odd bool) {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}

		return r
	}, line), strings.ContainsAny(line, "\u017f\u212a")
}

var (
	ipv4    = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	private = regexp.MustCompile(`/(?:Users|home)/([A-Za-z0-9._-]+)`)
	hunk    = regexp.MustCompile(`\+([0-9]+)`)
)

func main() {
	base := flag.String("base", "", "the commit unpushed work starts after (default: merge base with origin/main, else main)")
	flag.Parse()

	from := *base
	if from == "" {
		from = mergeBase()
	}

	if from == "" {
		fmt.Fprintln(os.Stderr, "publiccheck: no origin/main or main to compare with; nothing checked")

		return
	}

	home, _ := os.UserHomeDir()
	rules, err := banned(home, from)
	if err != nil {
		fmt.Fprintln(os.Stderr, "publiccheck:", err)
		os.Exit(2)
	}

	findings, err := scan(from, rules)
	if err != nil {
		fmt.Fprintln(os.Stderr, "publiccheck:", err)
		os.Exit(2)
	}

	if len(findings) == 0 {
		fmt.Printf("publiccheck: %s..HEAD clean (%d local names and ids checked)\n", short(from), len(rules))

		return
	}

	for _, f := range findings {
		fmt.Println(f)
	}

	for _, line := range summary(findings, short(from)) {
		fmt.Println(line)
	}

	os.Exit(1)
}

// summary is what main prints after the findings: one line for the names and addresses found, which says to use
// neutral names, and one for the AI attribution lines, which says to reword the commit.
func summary(findings []string, from string) []string {
	var names, credits int

	for _, f := range findings {
		if strings.Contains(f, attributionFinding) {
			credits++
		} else {
			names++
		}
	}

	var out []string

	if names > 0 {
		out = append(out, fmt.Sprintf("publiccheck: %d findings in %s..HEAD: use neutral names (alex, acme, box-ops, T-1), rewrite the unpushed commits",
			names, from))
	}

	if credits > 0 {
		out = append(out, fmt.Sprintf("publiccheck: %d commit message lines in %s..HEAD credit an AI assistant: reword the commit and drop the line "+
			"(git commit --amend for the last one, git rebase -i for an older one)", credits, from))
	}

	return out
}

// gitTimeout is how long one git call may take: the check runs in a hook and in CI, where a git that never answers
// (a stuck lock, a hook of the repository) must fail the check, not hold it. A variable so a test can shorten it.
var gitTimeout = 2 * time.Minute

func git(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.WaitDelay = 2 * time.Second

	out, err := cmd.Output()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("git %s: no answer in %s", args[0], gitTimeout)
	}

	return string(out), err
}

func mergeBase() string {
	for _, ref := range []string{"origin/main", "main"} {
		if out, err := git("merge-base", "HEAD", ref); err == nil {
			return strings.TrimSpace(out)
		}
	}

	return ""
}

func short(rev string) string { return rev[:min(len(rev), 7)] }

// banned is every word this machine's crews must not leak, as whole-word rules.
func banned(home, base string) ([]rule, error) {
	words := map[string]string{}

	add := func(what, w string) {
		w = strings.TrimSpace(w)
		if len(w) >= 2 && w != "default" && !neutral[strings.ToLower(w)] {
			words[w] = what
		}
	}

	zmina := filepath.Join(home, ".zmina")

	if dirs, err := filepath.Glob(filepath.Join(zmina, "*", "crew.yaml")); err == nil {
		for _, d := range dirs {
			add("crew name", filepath.Base(filepath.Dir(d)))
		}
	}

	var node struct {
		Name string `json:"name"`
	}
	if raw, err := os.ReadFile(filepath.Join(zmina, "mesh", "node.json")); err == nil && json.Unmarshal(raw, &node) == nil {
		add("node name", node.Name)
	}

	var peers []struct {
		Name string `json:"name"`
	}
	if raw, err := os.ReadFile(filepath.Join(zmina, "mesh", "peers.json")); err == nil && json.Unmarshal(raw, &peers) == nil {
		for _, p := range peers {
			add("node name", p.Name)
		}
	}

	if f, err := os.Open(filepath.Join(home, ".ssh", "config")); err == nil {
		for _, h := range sshHosts(f) {
			add("ssh host", h)
		}

		_ = f.Close()
	}

	// Task ids of the live ledgers; one the base tree already has (a doc's example) is not news.
	known := map[string]bool{}
	if out, err := git("grep", "-h", "-o", "-w", "-E", `T-[0-9]+`, base); err == nil {
		for _, id := range strings.Fields(out) {
			known[id] = true
		}
	}

	ledgers, _ := filepath.Glob(filepath.Join(zmina, "tasks", "T-*.json"))
	more, _ := filepath.Glob(filepath.Join(zmina, "*", "tasks", "T-*.json"))

	for _, p := range append(ledgers, more...) {
		id := strings.TrimSuffix(filepath.Base(p), ".json")
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "T-")); err == nil && n >= 10 && !known[id] {
			add("live task id", id)
		}
	}

	var rules []rule

	keys := make([]string, 0, len(words))
	for w := range words {
		keys = append(keys, w)
	}

	slices.Sort(keys)

	for _, w := range keys {
		re := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_-])(` + regexp.QuoteMeta(w) + `)(?:$|[^A-Za-z0-9_])`)
		rules = append(rules, rule{what: words[w] + " " + w, re: re, lower: len(w) <= 3 && w == strings.ToLower(w) && w != strings.ToUpper(w),
			hint: hintOf(w)})
	}

	deny := os.Getenv("ZMINA_PUBLIC_DENYLIST")
	if deny == "" {
		deny = filepath.Join(zmina, "public-denylist")
	}

	if raw, err := os.ReadFile(deny); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}

			re, err := regexp.Compile(line)
			if err != nil {
				return nil, fmt.Errorf("%s: %q: %w", deny, line, err)
			}

			rules = append(rules, rule{what: "denylist pattern", re: re})
		}
	}

	push := os.Getenv("ZMINA_PUSH_DENYLIST")
	if push == "" {
		push = filepath.Join(home, ".config", "zmina-push-denylist")
	}

	if raw, err := os.ReadFile(push); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			w := strings.TrimSpace(line)
			if w == "" {
				continue
			}

			re := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_])(` + regexp.QuoteMeta(w) + `)(?:$|[^A-Za-z0-9_])`)
			rules = append(rules, rule{what: "push denylist word " + w, re: re, glued: len(w) <= 3, hint: hintOf(w)})
		}
	}

	return rules, nil
}

// sshHosts are the names the Host lines of an ssh config give, read as ssh reads them (sshWords); a pattern
// (wildcards) or a negated one names no host. A line ssh would refuse (an unclosed quote) gives none.
func sshHosts(r io.Reader) []string {
	var hosts []string

	sc := bufio.NewScanner(r)
	for sc.Scan() {
		words, ok := sshWords(sc.Text())
		if !ok || len(words) < 2 || !strings.EqualFold(words[0], "host") {
			continue
		}

		for _, h := range words[1:] {
			if h != "" && !strings.ContainsAny(h, "*?!") {
				hosts = append(hosts, h)
			}
		}
	}

	return hosts
}

// sshWords splits an ssh config line as OpenSSH does: the keyword ends at whitespace or "=" ("Host=alex",
// "Host = alex"); its arguments are split as argv_split splits them — single or double quotes group a word and
// are taken off, a backslash escapes a quote, a backslash, or (outside quotes) a space, and an unquoted word that
// starts with # ends the line. ok is false for a line with an unclosed quote, which ssh refuses.
func sshWords(line string) (words []string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return nil, true
	}

	end := strings.IndexFunc(line, func(r rune) bool { return r == '=' || unicode.IsSpace(r) })
	if end < 0 {
		return []string{line}, true
	}

	words = []string{line[:end]}
	rest := strings.TrimLeftFunc(line[end:], unicode.IsSpace)
	rest = strings.TrimLeftFunc(strings.TrimPrefix(rest, "="), unicode.IsSpace)

	in := []rune(rest)
	for i := 0; i < len(in); {
		switch {
		case unicode.IsSpace(in[i]):
			i++
		case in[i] == '#':
			return words, true
		default:
			var word string
			if word, i, ok = sshWord(in, i); !ok {
				return nil, false
			}

			words = append(words, word)
		}
	}

	return words, true
}

// sshWord is the word of an ssh config line that starts at i, and where the next one may start; ok is false when
// it opens a quote it never closes.
func sshWord(in []rune, i int) (string, int, bool) {
	var (
		word  []rune
		quote rune
	)

	for ; i < len(in); i++ {
		c := in[i]

		switch {
		case quote == 0 && unicode.IsSpace(c):
			return string(word), i, true
		case c == '\\' && i+1 < len(in) && (in[i+1] == '\'' || in[i+1] == '"' || in[i+1] == '\\' ||
			quote == 0 && in[i+1] == ' '):
			i++
			word = append(word, in[i])
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case quote != 0 && c == quote:
			quote = 0
		default:
			word = append(word, c)
		}
	}

	return string(word), i, quote == 0
}

// neutral are the names fixtures and docs use on purpose.
var neutral = map[string]bool{"alex": true, "acme": true, "box": true, "box-ops": true, "ops": true, "laptop": true,
	"dev": true, "web": true, "localhost": true, "github.com": true, "gitlab.com": true}

// matches says whether line names the rule's word; for a short lowercase word its all-caps spelling does not count,
// and a glued short word joined to the word before it by a hyphen is part of that word.
func (r rule) matches(line string) bool {
	if !r.lower && !r.glued {
		return r.re.MatchString(line)
	}

	// Each search starts after the last word, not after the separator the match took ("GB gb").
	for pos := 0; pos < len(line); {
		m := r.re.FindStringSubmatchIndex(line[pos:])
		if m == nil {
			return false
		}

		start, end := pos+m[2], pos+m[3]
		w := line[start:end]

		switch {
		case r.lower && w == strings.ToUpper(w):
		case r.glued && start >= 2 && line[start-1] == '-' && alnum(line[start-2]):
		default:
			return true
		}

		pos = end
	}

	return false
}

func alnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// scan checks each unpushed commit's message and added lines. One git log gives them all, each commit as a NUL, its
// sha and message, a NUL, then its patch (as git show prints it, a merge's combined diff too): a git process per
// commit cost most of the check once hundreds were unpushed. Neither a message nor a patch holds a NUL (git takes
// a file with one for binary and prints no lines of it).
func scan(base string, rules []rule) ([]string, error) {
	log, err := git("log", "--reverse", "--cc", "--unified=0", "--no-color", "--no-ext-diff", "--format=%x00%H%n%B%x00",
		base+"..HEAD")
	if err != nil {
		return nil, err
	}

	parts := strings.Split(log, "\x00")
	if len(parts)%2 != 1 || strings.TrimSpace(parts[0]) != "" {
		return nil, fmt.Errorf("git log: %d parts, not a NUL, a message, a NUL and a patch for each commit", len(parts))
	}

	var out []string

	x := newIndex(rules)

	for i := 1; i < len(parts); i += 2 {
		rev, msg, _ := strings.Cut(parts[i], "\n")

		for n, line := range strings.Split(msg, "\n") {
			where := short(rev) + " message:" + strconv.Itoa(n+1)

			out = append(out, x.check(where, line)...)

			if !attributionKnown[rev] {
				out = append(out, attributed(where, line)...)
			}
		}

		file, n := "", 0

		for _, line := range strings.Split(parts[i+1], "\n") {
			switch {
			case strings.HasPrefix(line, "+++ "):
				file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			case strings.HasPrefix(line, "@@"):
				if m := hunk.FindStringSubmatch(line); m != nil {
					n, _ = strconv.Atoi(m[1])
				}
			case strings.HasPrefix(line, "+"):
				out = append(out, x.check(short(rev)+" "+file+":"+strconv.Itoa(n), untag(line[1:]))...)
				n++
			}
		}
	}

	return out, nil
}

// attributionFinding opens what a finding says about an AI attribution line, as main tells those from the names.
const attributionFinding = "AI attribution"

// assistant is a word that names an AI assistant or its vendor, as a whole word in a name or an address
// (noreply@anthropic.com, copilot-swe-agent[bot], the name Claude, the address of Claude Code).
const assistant = `(?:claude|anthropic|openai|chatgpt|gpt|codex|copilot|gemini|cursor(?:agent)?|aider|windsurf|codeium|tabnine)`

// edge is what may stand beside a whole word.
const edge = `[^\pL\pN]`

// attributions are the lines of a commit message that credit an AI assistant, which a public history does not
// carry: a trailer that names the assistant as an author, the credit line the tools add ("Generated with ..."), and
// a trailer that links the session. A line that only talks of an assistant ("fix the claude runtime adapter") is
// none of them, nor is a human's Co-Authored-By.
var attributions = []struct {
	what string
	re   *regexp.Regexp
}{
	{"co-author trailer", regexp.MustCompile(`(?i)^\s*(?:co-authored-by|co-developed-by|signed-off-by|assisted-by|` +
		`generated-by|authored-by|written-by|created-by)\s*:(?:.*` + edge + `)?` + assistant + `(?:$|` + edge + `)`)},
	{"generated-with line", regexp.MustCompile(`(?i)^` + edge + `*(?:generated|made|created|written|authored|built|assisted)\s+` +
		`(?:with|by|using)\s+` + edge + `{0,3}` + assistant + `(?:$|` + edge + `)`)},
	{"session trailer", regexp.MustCompile(`(?i)^\s*(?:` + assistant + `[-_][a-z0-9_-]*(?:session|conversation|chat|thread)[a-z0-9_-]*\s*:\s*\S|` +
		`[a-z0-9_-]*session(?:[-_](?:id|url|link))?\s*:\s*https?://)`)},
}

//go:embed attribution-known.txt
var attributionKnownFile string

// attributionKnown is the commits, by full sha, whose messages credit an AI assistant and are left as they are: they
// landed before the rule did, and the history is not rewritten. A variable so a test can set its own.
var attributionKnown = shaSet(attributionKnownFile)

// shaSet is the shas a list holds, one a line; a blank line and a # comment are left out.
func shaSet(list string) map[string]bool {
	set := map[string]bool{}

	for _, line := range strings.Split(list, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			set[line] = true
		}
	}

	return set
}

// attributed is what an AI attribution line says of line, a line of a commit message: the kind and the line itself,
// so the finding names the line to drop.
func attributed(where, line string) []string {
	for _, a := range attributions {
		if a.re.MatchString(line) {
			return []string{where + ": " + attributionFinding + " (" + a.what + "): " + strings.TrimSpace(line)}
		}
	}

	return nil
}

// check is what line names, by every rule.
func check(rules []rule, where, line string) []string { return newIndex(rules).check(where, line) }

// index finds the rules whose hint a line holds without a search of the line for each of a thousand hints in turn,
// which took most of the check's time: a hint of four letters or more is looked up by its first four at each place of
// the line, a shorter one searched for on its own.
type index struct {
	rules []rule
	long  map[uint32][]int // the rules of hints of four letters or more, by their first four
	short []int            // the rules of shorter hints
	seen  []uint32         // seen[r] == line: the hint of rule r is in the line being checked
	line  uint32
}

func newIndex(rules []rule) *index {
	x := &index{rules: rules, long: map[uint32][]int{}, seen: make([]uint32, len(rules))}

	for i, r := range rules {
		switch {
		case len(r.hint) >= 4:
			k := first4(r.hint)
			x.long[k] = append(x.long[k], i)
		case r.hint != "":
			x.short = append(x.short, i)
		}
	}

	return x
}

func first4(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// hold marks the rules whose hint fold holds, as the rules of this line.
func (x *index) hold(fold string) {
	x.line++
	if x.line == 0 {
		clear(x.seen)
		x.line = 1
	}

	if len(x.long) > 0 {
		for i := 0; i+4 <= len(fold); i++ {
			for _, r := range x.long[first4(fold[i:])] {
				if strings.HasPrefix(fold[i:], x.rules[r].hint) {
					x.seen[r] = x.line
				}
			}
		}
	}

	for _, r := range x.short {
		if strings.Contains(fold, x.rules[r].hint) {
			x.seen[r] = x.line
		}
	}
}

func (x *index) check(where, line string) []string {
	var out []string

	fold, odd := folded(line)
	if !odd {
		x.hold(fold)
	}

	for i, r := range x.rules {
		if r.hint != "" && !odd && x.seen[i] != x.line {
			continue
		}

		if r.matches(line) {
			out = append(out, where+": "+r.what)
		}
	}

	for _, ip := range ipv4.FindAllString(line, -1) {
		if !harmlessIP(ip) {
			out = append(out, where+": IP address "+ip)
		}
	}

	for _, m := range private.FindAllStringSubmatch(line, -1) {
		if !neutral[strings.ToLower(m[1])] && m[1] != "you" && m[1] != "me" && m[1] != "user" {
			out = append(out, where+": private path "+m[0])
		}
	}

	return out
}

// elements are the names of HTML elements: a crew or host may be named like one, and pages and styles use them.
var elements = []string{"a", "abbr", "address", "article", "aside", "audio", "b", "blockquote", "body", "br",
	"button", "canvas", "caption", "code", "col", "colgroup", "dd", "del", "details", "dfn", "dialog", "div", "dl",
	"dt", "em", "fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6", "head",
	"header", "hr", "html", "i", "iframe", "img", "input", "ins", "kbd", "label", "legend", "li", "link", "main",
	"mark", "meta", "nav", "ol", "optgroup", "option", "output", "p", "pre", "q", "s", "samp", "section", "select",
	"small", "source", "span", "strong", "style", "sub", "summary", "sup", "svg", "table", "tbody", "td",
	"template", "textarea", "tfoot", "th", "thead", "time", "title", "tr", "u", "ul", "var", "video"}

// tagUses are an element's name used as markup in an added line: a tag (<td>, </td>), a quoted name in code
// ("td"), and a CSS selector that ends in one ({ or > after it). They are the pre-push hook's untag rules, the same
// in the same order, for every element: a name the hook would let through as a tag passes here too, and a crew named
// like an element is still found everywhere else.
var tagUses = func() []struct {
	re   *regexp.Regexp
	with string
} {
	names := "(?:" + strings.Join(elements, "|") + ")"

	return []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`</?` + names + `([[:space:]>])`), "<x$1"},
		{regexp.MustCompile("([\"'`])" + names + "([\"'`])"), "${1}x$2"},
		{regexp.MustCompile(`([|.])` + names + `([|.])thead`), "${1}x${2}thead"},
		{regexp.MustCompile(`(^|[^[:alnum:]_-])` + names + `([[:space:]]*[{>])`), "${1}x$2"},
	}
}()

// untag blanks the elements' names used as markup in an added line (not in a commit message), as the pre-push hook
// does.
func untag(line string) string {
	for _, u := range tagUses {
		line = u.re.ReplaceAllString(line, u.with)
	}

	return line
}

// harmlessIP is loopback, unspecified, the documentation ranges, or not an address at all (a version, 1.2.3.400).
func harmlessIP(ip string) bool {
	parts := strings.Split(ip, ".")
	for _, p := range parts {
		if n, err := strconv.Atoi(p); err != nil || n > 255 {
			return true
		}
	}

	for _, prefix := range []string{"127.", "0.0.0.0", "192.0.2.", "198.51.100.", "203.0.113.", "255.255.255."} {
		if strings.HasPrefix(ip, prefix) {
			return true
		}
	}

	return false
}
