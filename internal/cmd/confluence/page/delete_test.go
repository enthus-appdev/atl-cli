package page

import (
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/testutil"
)

func TestDeleteNeedsForce(t *testing.T) {
	testutil.NeedsForce(t, NewCmdDelete, "deletion canceled", "123")
}
