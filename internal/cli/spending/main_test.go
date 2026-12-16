package spending

import (
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/clitest"
)

func TestMain(m *testing.M) { os.Exit(clitest.Main(m, nil)) }
