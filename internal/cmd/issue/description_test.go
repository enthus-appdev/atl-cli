package issue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/enthus-appdev/atl-cli/internal/iostreams"
)

func TestDescriptionFromFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	body := write("body.md", "## Goal\n\n`$x` stays as it is\n")

	for _, tt := range []struct {
		name    string
		args    []string
		want    string
		wantErr string
	}{
		{"file", []string{"--description-file", body}, "## Goal\n\n`$x` stays as it is\n", ""},
		{"text", []string{"--description", "hi"}, "hi", ""},
		{"neither", nil, "", ""},
		{"empty file", []string{"--description-file", write("empty.md", " \n")}, "", "is empty"},
		{"missing file", []string{"--description-file", filepath.Join(dir, "none.md")}, "", "failed to read description file"},
		{"empty path", []string{"--description-file", ""}, "", "needs a path"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var text, file string
			cmd := &cobra.Command{}
			cmd.Flags().StringVar(&text, "description", "", "")
			addDescriptionFileFlag(cmd, &file)
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}
			got, err := descriptionFromFile(cmd, file, text)
			if got != tt.want || (err == nil) != (tt.wantErr == "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got %q, %v; want %q, error with %q", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// The commands have to read the file before they need a login.
func TestDescriptionFileIsWired(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.md")
	for _, tt := range []struct {
		name string
		cmd  *cobra.Command
		args []string
	}{
		{"create", NewCmdCreate(iostreams.Test()), []string{"--project", "NX", "--type", "Bug", "--summary", "x"}},
		{"edit", NewCmdEdit(iostreams.Test()), []string{"NX-1"}},
	} {
		for _, args := range [][]string{
			{"--description-file", missing, "failed to read description file"},
			{"--description-file", missing, "--description", "hi", "none of the others can be"},
		} {
			flags, want := args[:len(args)-1], args[len(args)-1]
			tt.cmd.SetArgs(append(append([]string{}, tt.args...), flags...))
			tt.cmd.SilenceUsage, tt.cmd.SilenceErrors = true, true
			if err := tt.cmd.Execute(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %v: error = %v, want %q in it", tt.name, flags, err, want)
			}
		}
	}
}
