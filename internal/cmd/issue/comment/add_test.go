package comment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enthus-appdev/atl-cli/internal/iostreams"
)

func TestNewCmdAdd_BodyFileFlag(t *testing.T) {
	ios := iostreams.Test()
	cmd := NewCmdAdd(ios)

	t.Run("body-file flag exists", func(t *testing.T) {
		f := cmd.Flags().Lookup("body-file")
		if f == nil {
			t.Fatal("expected --body-file flag to exist")
		}
	})

	t.Run("body flag shorthand", func(t *testing.T) {
		f := cmd.Flags().ShorthandLookup("b")
		if f == nil {
			t.Fatal("expected -b shorthand for --body")
		}
	})
}

func TestNewCmdAdd_InternalFlag(t *testing.T) {
	cmd := NewCmdAdd(iostreams.Test())

	f := cmd.Flags().Lookup("internal")
	if f == nil {
		t.Fatal("expected --internal flag to exist")
	}
	if f.DefValue != "false" {
		t.Errorf("expected --internal to default to false, got %q", f.DefValue)
	}
}

func TestNewCommentOptions_PassesInternal(t *testing.T) {
	got := newCommentOptions(&AddOptions{
		Internal:       true,
		VisibilityType: "role",
		VisibilityName: "Service Desk Team",
	})

	if !got.Internal {
		t.Error("expected Internal to be passed through")
	}
	if got.VisibilityType != "role" || got.VisibilityName != "Service Desk Team" {
		t.Errorf("expected visibility to be passed through, got %q/%q", got.VisibilityType, got.VisibilityName)
	}
}

func TestNewCmdAdd_Validation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		flags   map[string]string
		wantErr string
	}{
		{
			name:    "body and body-file mutually exclusive",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"body": "text", "body-file": "file.md"},
			wantErr: "--body and --body-file are mutually exclusive",
		},
		{
			name:    "neither body nor body-file",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{},
			wantErr: "--body or --body-file is required",
		},
		{
			name:    "body-file does not exist",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"body-file": "/nonexistent/path/file.md"},
			wantErr: "failed to read body file",
		},
		{
			name:    "body-file is empty",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"body-file": os.DevNull},
			wantErr: "is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ios := iostreams.Test()
			cmd := NewCmdAdd(ios)

			for k, v := range tt.flags {
				if err := cmd.Flags().Set(k, v); err != nil {
					t.Fatalf("failed to set flag %s: %v", k, err)
				}
			}

			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestNewCmdAdd_BodyFileReadsContent(t *testing.T) {
	tmpDir := t.TempDir()
	bodyFile := filepath.Join(tmpDir, "comment.md")
	content := "Hello **world** from file"
	if err := os.WriteFile(bodyFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}

	ios := iostreams.Test()
	cmd := NewCmdAdd(ios)

	if err := cmd.Flags().Set("body-file", bodyFile); err != nil {
		t.Fatalf("failed to set flag: %v", err)
	}
	cmd.SetArgs([]string{"PROJ-1"})

	// The command will fail at the API call (no config), but body-file reading happens first.
	// If it fails with "failed to read body file", the file reading is broken.
	err := cmd.Execute()
	if err == nil {
		t.Skip("command succeeded unexpectedly (API config available)")
	}
	if strings.Contains(err.Error(), "failed to read body file") {
		t.Errorf("body file should have been read successfully, got: %v", err)
	}
}

func TestNewCmdEdit_Validation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		flags   map[string]string
		wantErr string
	}{
		{
			name:    "id required",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"body": "text"},
			wantErr: "--id is required",
		},
		{
			name:    "body and body-file mutually exclusive",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"id": "123", "body": "text", "body-file": "file.md"},
			wantErr: "--body and --body-file are mutually exclusive",
		},
		{
			name:    "neither body nor body-file",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"id": "123"},
			wantErr: "--body or --body-file is required",
		},
		{
			name:    "body-file does not exist",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"id": "123", "body-file": "/nonexistent/path/file.md"},
			wantErr: "failed to read body file",
		},
		{
			name:    "body-file is empty",
			args:    []string{"PROJ-1"},
			flags:   map[string]string{"id": "123", "body-file": os.DevNull},
			wantErr: "is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ios := iostreams.Test()
			cmd := NewCmdEdit(ios)

			for k, v := range tt.flags {
				if err := cmd.Flags().Set(k, v); err != nil {
					t.Fatalf("failed to set flag %s: %v", k, err)
				}
			}

			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestNewCmdEdit_BodyFileReadsContent(t *testing.T) {
	tmpDir := t.TempDir()
	bodyFile := filepath.Join(tmpDir, "comment.md")
	content := "Updated comment from file"
	if err := os.WriteFile(bodyFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}

	ios := iostreams.Test()
	cmd := NewCmdEdit(ios)

	if err := cmd.Flags().Set("id", "12345"); err != nil {
		t.Fatalf("failed to set flag: %v", err)
	}
	if err := cmd.Flags().Set("body-file", bodyFile); err != nil {
		t.Fatalf("failed to set flag: %v", err)
	}
	cmd.SetArgs([]string{"PROJ-1"})

	err := cmd.Execute()
	if err == nil {
		t.Skip("command succeeded unexpectedly (API config available)")
	}
	if strings.Contains(err.Error(), "failed to read body file") {
		t.Errorf("body file should have been read successfully, got: %v", err)
	}
}
