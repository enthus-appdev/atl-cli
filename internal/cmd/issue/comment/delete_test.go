package comment

import (
	"strings"
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/iostreams"
)

func TestDeleteNeedsForce(t *testing.T) {
	// Without a configuration, a command that passes the check stops at "no host configured".
	t.Setenv("ATLASSIAN_CONFIG_DIR", t.TempDir())
	t.Setenv("ATLASSIAN_CONTEXT", "")

	const refused, passed = "add --force", "no host configured"
	for _, tt := range []struct {
		name     string
		terminal bool
		args     []string
		want     string
	}{
		{"no terminal", false, []string{"PROJ-1", "--id", "5"}, refused},
		{"json in a terminal", true, []string{"PROJ-1", "--id", "5", "--json"}, refused},
		{"force", false, []string{"PROJ-1", "--id", "5", "--force"}, passed},
		{"force with json", false, []string{"PROJ-1", "--id", "5", "--json", "--force"}, passed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ios := iostreams.Test()
			ios.IsStdinTTY = tt.terminal
			cmd := NewCmdDelete(ios)
			cmd.SetArgs(tt.args)
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}
