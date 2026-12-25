package comment

import (
	"strings"
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/iostreams"
)

func TestDeleteJSONNeedsForce(t *testing.T) {
	// No configuration: a command that gets past the check fails on that instead.
	t.Setenv("ATLASSIAN_CONFIG_DIR", t.TempDir())
	t.Setenv("ATLASSIAN_CONTEXT", "")

	for _, tt := range []struct {
		name    string
		args    []string
		refused bool
	}{
		{"json alone", []string{"PROJ-1", "--id", "5", "--json"}, true},
		{"json with force", []string{"PROJ-1", "--id", "5", "--json", "--force"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewCmdDelete(iostreams.Test())
			cmd.SetArgs(tt.args)
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := strings.Contains(err.Error(), "add --force"); got != tt.refused {
				t.Errorf("refused = %v, want %v (error: %v)", got, tt.refused, err)
			}
		})
	}
}
