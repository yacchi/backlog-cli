package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestLimitFlagsHaveShorthandL guards the limit-flag convention: every command
// that defines its own --limit flag must also expose the -L shorthand.
func TestLimitFlagsHaveShorthandL(t *testing.T) {
	seen := 0
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if f := cmd.Flags().Lookup("limit"); f != nil {
			seen++
			if f.Shorthand != "L" {
				t.Errorf("command %q has --limit without shorthand L (got %q)", cmd.CommandPath(), f.Shorthand)
			}
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)

	if seen == 0 {
		t.Fatal("no --limit flags found in command tree; walk is broken")
	}
}

func TestLimitShorthandParses(t *testing.T) {
	tests := []string{
		"issue comment list",
		"project list",
		"wiki list",
		"markdown logs",
		"markdown migrate logs",
	}
	for _, path := range tests {
		t.Run(path, func(t *testing.T) {
			c, _, err := rootCmd.Find(strings.Fields(path))
			if err != nil {
				t.Fatalf("find %q: %v", path, err)
			}
			if c.CommandPath() != "backlog "+path {
				t.Fatalf("found %q, want backlog %s", c.CommandPath(), path)
			}

			f := c.Flags().Lookup("limit")
			if f == nil {
				t.Fatalf("%q has no --limit flag", path)
			}
			orig := f.DefValue
			defer func() { _ = c.Flags().Set("limit", orig) }()

			if err := c.Flags().Parse([]string{"-L", "5"}); err != nil {
				t.Fatalf("parse -L 5: %v", err)
			}
			if got := f.Value.String(); got != "5" {
				t.Errorf("limit = %q, want %q", got, "5")
			}
		})
	}
}
