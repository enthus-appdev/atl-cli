package comment

import (
	"os"
	"testing"
)

// TestMain gives every test in this package an empty configuration. The commands here
// write to Jira, and with a stored login a test that passes the argument checks would
// send its request to the live site.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "atl-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("ATLASSIAN_CONFIG_DIR", dir)
	os.Setenv("ATLASSIAN_CONTEXT", "")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
