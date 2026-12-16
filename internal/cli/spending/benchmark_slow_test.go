//go:build slow

package spending

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/benchmark"
	"github.com/stretchr/testify/require"
)

func TestBenchmarkAdapter(t *testing.T) {
	crew := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")
	path := filepath.Join(t.TempDir(), "suite.json")
	raw := `{"variants":[{"name":"solo","role":"dev","model":"small","strategy":"one","team":["dev"]},{"name":"pair","role":"dev","model":"large","strategy":"two","team":["dev","qa"]}],"cases":[{"id":"case","workload":"single","input":"a","expected":"answer"}]}`
	require.NoError(t, os.WriteFile(path, []byte(raw), 0600))
	argv := []string{"benchmark", "run", path, "--", "sh", "-c", `test ! -f seen || exit 1; cat >seen; if grep -q 'expected' seen; then exit 2; fi; echo '{"answer":"answer"}'`}
	out, _, err := zm(t, crew, argv...)
	require.NoError(t, err)
	var report benchmark.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Trials, 2)
	require.True(t, report.Trials[1].Pass)
	require.Empty(t, report.Workloads[0].Preferred)
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, crew, argv...)
	require.ErrorContains(t, err, "owner")
}

func TestBenchmarkExample(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	dir, err := filepath.Abs("../../../examples/benchmark")
	require.NoError(t, err)
	crew := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")
	raw, _, err := zm(t, crew, "benchmark", "run", filepath.Join(dir, "cases.json"), "--repeat", "2", "--timeout", "5s", "--", python, filepath.Join(dir, "offline.py"))
	require.NoError(t, err)
	var report benchmark.Report
	require.NoError(t, json.Unmarshal([]byte(raw), &report))
	require.Len(t, report.Trials, 16)
	require.Equal(t, "checked", report.Workloads[0].Preferred)
	require.Equal(t, "one", report.Workloads[1].Preferred)
	t.Log(raw)
}
