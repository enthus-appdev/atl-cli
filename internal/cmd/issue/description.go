package issue

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// addDescriptionFileFlag adds --description-file next to --description.
func addDescriptionFileFlag(cmd *cobra.Command, file *string) {
	cmd.Flags().StringVar(file, "description-file", "", "Read the description from a file (mutually exclusive with --description)")
	cmd.MarkFlagsMutuallyExclusive("description", "description-file")
}

// descriptionFromFile returns the text of the --description-file of cmd, or
// text when the flag is not set. An empty file is an error: the issue would
// silently get no description, or keep its old one.
func descriptionFromFile(cmd *cobra.Command, file, text string) (string, error) {
	if !cmd.Flags().Changed("description-file") {
		return text, nil
	}
	if file == "" {
		return "", errors.New("--description-file needs a path")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("failed to read description file: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("description file %s is empty", file)
	}
	return string(data), nil
}
