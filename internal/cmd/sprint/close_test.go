package sprint

import (
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/testutil"
)

func TestCloseNeedsForce(t *testing.T) {
	testutil.NeedsForce(t, newCmdClose, testutil.NoHost, "123")
}
