// Package testutil holds helpers shared by the command tests.
package testutil

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/enthus-appdev/atl-cli/internal/iostreams"
)

// RunWithEmptyConfig runs a package's tests with an empty configuration and returns the
// exit code for TestMain. The commands write to Jira and Confluence, and with a stored
// login a test that passes the argument checks would send its request to the live site.
func RunWithEmptyConfig(m *testing.M) int {
	dir, err := os.MkdirTemp("", "atl-test")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	for name, value := range map[string]string{"ATLASSIAN_CONFIG_DIR": dir, "ATLASSIAN_CONTEXT": ""} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	return m.Run()
}

// NoHost is part of the error of a command that needs a configuration and has none.
const NoHost = "no host configured"

// NeedsForce checks that a command which asks for confirmation refuses to run with --json
// or without a terminal, unless --force is given. args are the arguments of a valid call.
// asked is the error of a call in a terminal whose question gets no answer; a command that
// needs the client before it can ask stops at NoHost instead.
func NeedsForce(t *testing.T, newCmd func(*iostreams.IOStreams) *cobra.Command, asked string, args ...string) {
	t.Helper()
	// Without a configuration, a command that passes the check stops at NoHost.
	t.Setenv("ATLASSIAN_CONFIG_DIR", t.TempDir())
	t.Setenv("ATLASSIAN_CONTEXT", "")

	const refused, passed = "add --force", NoHost
	for _, tt := range []struct {
		name     string
		terminal bool
		flags    []string
		want     string
	}{
		{"no terminal", false, nil, refused},
		{"json in a terminal", true, []string{"--json"}, refused},
		{"question in a terminal", true, nil, asked},
		{"force", false, []string{"--force"}, passed},
		{"force with json", false, []string{"--json", "--force"}, passed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ios := iostreams.Test()
			ios.IsStdinTTY = tt.terminal
			cmd := newCmd(ios)
			cmd.SetArgs(append(append([]string{}, args...), tt.flags...))
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}
