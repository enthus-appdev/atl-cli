// Package iostreams provides I/O stream abstractions for the Atlassian CLI.
//
// This package wraps stdin, stdout, and stderr to enable:
//   - Easy testing by substituting real streams with buffers
//   - Terminal detection for interactive features
//   - Color output management respecting NO_COLOR environment variable
//
// Usage in commands:
//
//	func runMyCommand(opts *Options) error {
//	    fmt.Fprintf(opts.IO.Out, "Hello, World!\n")
//	    return nil
//	}
//
// Usage in tests:
//
//	func TestMyCommand(t *testing.T) {
//	    ios := iostreams.Test()
//	    // Command output goes to io.Discard
//	}
package iostreams

import (
	"fmt"
	"io"
	"os"

	"github.com/mattn/go-isatty"
)

// IOStreams provides access to standard input, output, and error streams.
// It abstracts the I/O for easier testing and flexibility.
//
// The struct also tracks whether each stream is connected to a terminal (TTY),
// which is useful for deciding whether to use interactive features or colors.
type IOStreams struct {
	In     io.Reader
	Out    io.Writer
	ErrOut io.Writer

	// IsStdinTTY indicates if stdin is a terminal
	IsStdinTTY bool
	// IsStdoutTTY indicates if stdout is a terminal
	IsStdoutTTY bool
	// IsStderrTTY indicates if stderr is a terminal
	IsStderrTTY bool

	// colorEnabled indicates if colored output should be used
	colorEnabled bool
}

// System returns IOStreams connected to the system's standard streams.
func System() *IOStreams {
	stdoutIsTTY := isTerminal(os.Stdout)
	stderrIsTTY := isTerminal(os.Stderr)

	ios := &IOStreams{
		In:          os.Stdin,
		Out:         os.Stdout,
		ErrOut:      os.Stderr,
		IsStdinTTY:  isTerminal(os.Stdin),
		IsStdoutTTY: stdoutIsTTY,
		IsStderrTTY: stderrIsTTY,
	}

	// Enable color by default if stdout is a TTY and NO_COLOR is not set
	ios.colorEnabled = stdoutIsTTY && os.Getenv("NO_COLOR") == ""

	return ios
}

// Test returns IOStreams suitable for testing.
func Test() *IOStreams {
	return &IOStreams{
		In:           &nullReader{},
		Out:          io.Discard,
		ErrOut:       io.Discard,
		IsStdinTTY:   false,
		IsStdoutTTY:  false,
		IsStderrTTY:  false,
		colorEnabled: false,
	}
}

// CanConfirm returns an error when a command has to ask before it acts but nobody
// can answer: with JSON output or without a terminal. An output format or a missing
// terminal is not a yes, so only force lets such a command pass.
func (ios *IOStreams) CanConfirm(force, jsonOutput bool, action string) error {
	if force || (!jsonOutput && ios.IsStdinTTY) {
		return nil
	}
	return fmt.Errorf("cannot ask for confirmation with --json or without a terminal: add --force to %s", action)
}

// ColorEnabled returns true if colored output should be used.
func (ios *IOStreams) ColorEnabled() bool {
	return ios.colorEnabled
}

// SetColorEnabled sets whether colored output should be used.
func (ios *IOStreams) SetColorEnabled(enabled bool) {
	ios.colorEnabled = enabled
}

// isTerminal checks if a file is a terminal.
func isTerminal(f *os.File) bool {
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}

// nullReader is an io.Reader that always returns EOF.
type nullReader struct{}

func (r *nullReader) Read(p []byte) (n int, err error) {
	return 0, io.EOF
}
