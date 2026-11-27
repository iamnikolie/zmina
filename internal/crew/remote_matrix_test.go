package crew

import (
	"fmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestRemoteControlForEveryCombination(t *testing.T) {
	for _, rt := range []string{"claude", "codex"} {
		for _, ck := range []string{"", "false", "true"} {
			for _, rk := range []string{"", "false", "true"} {
				for _, dispatcher := range []bool{false, true} {
					for _, copyRole := range []bool{false, true} {
						// Dispatchers do not have instances in the public API.
						if dispatcher && copyRole {
							continue
						}
						t.Run(fmt.Sprintf("%s/crew=%s/role=%s/dispatcher=%t/copy=%t", rt, ck, rk, dispatcher, copyRole), func(t *testing.T) {
							name := "dev"
							if dispatcher {
								name = "dispatcher"
							}
							body := "dir: " + t.TempDir() + "\n"
							if ck != "" {
								body += "remote_control: " + ck + "\n"
							}
							body += "roles:\n"
							if !dispatcher {
								body += "  dispatcher:\n"
							}
							body += "  " + name + ":\n    runtime: " + rt + "\n"
							if rk != "" {
								body += "    remote_control: " + rk + "\n"
							}
							c, err := Load(write(t, body))
							if rt == "codex" && rk == "true" {
								require.ErrorContains(t, err, "Claude-only")
								return
							}
							require.NoError(t, err)
							role := c.Roles[name]
							if copyRole {
								role = role.Instance(2)
							}
							want := false
							if rt == "claude" {
								if rk != "" {
									want = rk == "true"
								} else if dispatcher {
									want = true
								} else {
									want = ck != "false"
								}
							}
							assert.Equal(t, want, c.RemoteControlFor(role))
						})
					}
				}
			}
		}
	}
}
