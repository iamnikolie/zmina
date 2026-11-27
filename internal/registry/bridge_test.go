package registry

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryReadsTheBridgeSession(t *testing.T) {
	for _, tc := range []struct {
		name, field, want string
		bad               bool
	}{
		{"old", "", "", false}, {"new", `,"bridgeSessionId":"session_alpha"`, "session_alpha", false},
		{"null", `,"bridgeSessionId":null`, "", false}, {"corrupt", `,"bridgeSessionId":42`, "", true},
		{"path is inert", `,"bridgeSessionId":"../../outside"`, "../../outside", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ns := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(ns, "sessions"), 0700))
			require.NoError(t, os.WriteFile(filepath.Join(ns, "sessions", "42.json"), []byte(`{"pid":42,"status":"idle","sessionId":"sid-alpha"`+tc.field+`}`), 0600))
			reg := Registry{Namespace: ns}
			got, err := reg.ByPID(42)
			if tc.bad {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.BridgeSessionID)
		})
	}
}
