package comment

import (
	"os"
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/testutil"
)

func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithEmptyConfig(m))
}
