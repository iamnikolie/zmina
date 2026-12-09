package donecheck

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goTestOutput is make verify's output as go test prints it: a failing test and a test timeout among many packages that pass,
// the failures well before the last lines a Result's tail keeps.
func goTestOutput() string {
	var b strings.Builder

	b.WriteString("go run ./tools/publiccheck\ngolangci-lint run --allow-parallel-runners\n0 issues.\n")
	b.WriteString("--- FAIL: TestOne (0.02s)\n    one_test.go:12: \n        \tError Trace:\tone_test.go:12\n" +
		"        \tError:      \tNot equal: \n        \t            \texpected: \"/var/x\"\n        \t            \tactual  : \"/private/var/x\"\n" +
		"    --- FAIL: TestOne/sub (0.00s)\n        one_test.go:20: wrong\nFAIL\nFAIL\tacme/one\t0.512s\n")

	for i := range 60 {
		fmt.Fprintf(&b, "ok  \tacme/pkg%d\t0.%03ds\n", i, i)
	}

	b.WriteString("panic: test timed out after 25m0s\n\trunning tests:\n\t\tTestSlow (25m0s)\n\ngoroutine 7 [running]:\n" +
		"testing.(*M).startAlarm.func1()\nFAIL\tacme/slow\t1500.012s\n?   \tacme/nothing\t[no test files]\nFAIL\n" +
		"make: *** [test-fast] Error 1\n")

	return b.String()
}

// A failed run keeps the lines that say what failed from the whole output, in their order, with what each test printed under
// its --- FAIL; the passing packages, the commands and make's own line are left out.
func TestRunKeepsTheLinesThatSayWhatFailed(t *testing.T) {
	r := run(t, "cat <<'EOF'\n"+goTestOutput()+"EOF\nexit 2", nil)
	require.Equal(t, 2, r.Exit)
	assert.NotContains(t, r.Tail(), "TestOne", "the tail alone misses the failure")

	want := "--- FAIL: TestOne (0.02s)\n    one_test.go:12: \n        \tError Trace:\tone_test.go:12\n" +
		"        \tError:      \tNot equal: \n        \t            \texpected: \"/var/x\"\n        \t            \tactual  : \"/private/var/x\"\n" +
		"    --- FAIL: TestOne/sub (0.00s)\n        one_test.go:20: wrong\nFAIL\tacme/one\t0.512s\n" +
		"panic: test timed out after 25m0s\n\trunning tests:\n\t\tTestSlow (25m0s)\ngoroutine 7 [running]:\n" +
		"testing.(*M).startAlarm.func1()\nFAIL\tacme/slow\t1500.012s"
	assert.Equal(t, want, r.Failures)
	assert.Equal(t, want, r.Failing())
}

// What failed is bounded: a test that prints without end gives failBlock lines, and many failures stop near FailBytes, the
// later headings still in up to failHeads more, the count of what was left out at the end.
func TestFailingIsBounded(t *testing.T) {
	var b strings.Builder

	for i := range 200 {
		fmt.Fprintf(&b, "--- FAIL: TestMany%d (0.00s)\n", i)

		for j := range 30 {
			fmt.Fprintf(&b, "    many_test.go:%d: %s\n", j, strings.Repeat("x", 60))
		}
	}

	b.WriteString("FAIL\tacme/many\t0.1s\n")

	f := &failing{}
	f.write([]byte(b.String()))
	got := f.summary(nil)

	assert.LessOrEqual(t, len(got), FailBytes+failHeads+40)
	assert.Equal(t, failBlock, strings.Count(got[:strings.Index(got, "--- FAIL: TestMany1 ")], "many_test.go"))
	assert.Regexp(t, `\n… \d+ more lines$`, got)
}

// A line comes in pieces as the command writes it; a secret's value is blanked; with no failing lines, the end of the output
// says what failed (a lint error, make's line).
func TestFailingReadsLinesInPiecesAndFallsBackToTheTail(t *testing.T) {
	f := &failing{}
	for _, p := range []string{"--- FA", "IL: TestX (0.0", "0s)\n    x_test.go:1: token s3cretvalue1\n", "FAIL\tacme/x\t0.1s"} {
		f.write([]byte(p))
	}

	assert.Equal(t, "--- FAIL: TestX (0.00s)\n    x_test.go:1: token [redacted]\nFAIL\tacme/x\t0.1s", f.summary([]string{"s3cretvalue1"}))

	r := run(t, "for i in 1 2 3 4 5 6 7 8 9 10 11 12; do echo line $i; done; echo 'x.go:3:1: unused (unused)'; exit 1", nil)
	assert.Empty(t, r.Failures)
	assert.Equal(t, "line 4\nline 5\nline 6\nline 7\nline 8\nline 9\nline 10\nline 11\nline 12\nx.go:3:1: unused (unused)", r.Failing())
	assert.Empty(t, Result{}.Failing())
}

// With -v, as testshard prints a failing shard, a test's lines come between its === RUN and its --- FAIL: they are kept with it;
// a passing test's are not.
func TestFailingKeepsWhatAVerboseTestPrintedBeforeItFailed(t *testing.T) {
	out := "testshard: shard 1/3: 545 tests, 13m16s\nok  \tacme/cmd\t748.113s\ntestshard: shard 2/3: 550 tests, exit 1 after 10m13s\n" +
		"=== RUN   TestReal\n    real_test.go:44: tool 1.0\n=== RUN   TestReal/on\n    real_test.go:47: \n" +
		"        \tError:      \tCondition never satisfied\n--- FAIL: TestReal/on (8.57s)\n=== RUN   TestOther\n" +
		"    other_test.go:9: passing noise\n--- PASS: TestOther (0.01s)\n--- FAIL: TestReal (22.88s)\nFAIL\nFAIL\tacme/cmd\t608.659s\n" +
		"make: *** [test-fast] Error 1\n"

	f := &failing{}
	f.write([]byte(out))
	assert.Equal(t, "    real_test.go:47: \n        \tError:      \tCondition never satisfied\n--- FAIL: TestReal/on (8.57s)\n"+
		"--- FAIL: TestReal (22.88s)\nFAIL\tacme/cmd\t608.659s", f.summary(nil))
}
