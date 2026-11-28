package peernote

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContent(t *testing.T) {
	assert.Empty(t, Content("the dump is ready; see https://example.com/a/b and T-1"))
	assert.Empty(t, Content("cmd/node.go changed"), "a path in a repository is no machine's path")
	assert.Contains(t, Content("at /srv/acme/clients.csv now"), "names a path (/srv/acme/clients.csv)")
	assert.Contains(t, Content("see ~/acme/prices.xlsx"), "names a path (~/acme/prices.xlsx)")
	assert.Contains(t, Content("path=/home/alex/x"), "names a path")
	assert.Equal(t, "", Content(strings.Repeat("ä", LongAfter)), "counted in characters")
	assert.Equal(t, "901 characters (over 900)", Content(strings.Repeat("ä", LongAfter+1)))
	assert.Equal(t, "names a path (/srv/"+strings.Repeat("a", 55)+"…)", Content("/srv/"+strings.Repeat("a", 80)), "a long path is cut")
}
