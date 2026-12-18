package category

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
)

var (
	createName string
)

var createCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a category",
	Long: `Create a new category in the project.

Examples:
  backlog category create --name "Bug"
  backlog category create --name "Feature" -p PROJECT_KEY`,
	RunE: runCreate,
}

func init() {
	createCmd.Flags().StringVarP(&createName, "name", "n", "", "Category name (required)")
	_ = createCmd.MarkFlagRequired("name")
	cmdutil.AddDryRunFlag(createCmd)
}

func runCreate(cmd *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(cmd)
	if err != nil {
		return err
	}

	if err := cmdutil.RequireProject(cfg); err != nil {
		return err
	}

	projectKey := cmdutil.GetCurrentProject(cfg)

	if cmdutil.IsDryRun(cmd) {
		return cmdutil.OutputDryRun(os.Stdout, cmdutil.DryRunRequest{
			Method: "POST",
			Path:   "/api/v2/projects/" + projectKey + "/categories",
			Params: map[string]any{"name": createName},
		})
	}

	category, err := client.CreateCategory(cmd.Context(), projectKey, createName)
	if err != nil {
		return fmt.Errorf("failed to create category: %w", err)
	}

	profile := cfg.CurrentProfile()
	return cmdutil.OutputCreate(os.Stdout, profile, cmdutil.CreateOutput{
		Full: category,
		Minimal: cmdutil.NamedCreated{
			ID:      category.ID.Value,
			Name:    category.Name.Value,
			Created: true,
		},
		Text: func() error {
			fmt.Printf("Created category: %s (ID: %d)\n", category.Name.Value, category.ID.Value)
			return nil
		},
	})
}
