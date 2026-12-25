package comment

import (
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/testutil"
)

func TestDeleteNeedsForce(t *testing.T) {
	testutil.NeedsForce(t, NewCmdDelete, testutil.NoHost, "PROJ-1", "--id", "5")
}
