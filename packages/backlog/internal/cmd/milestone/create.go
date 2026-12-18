package milestone

import (
	"fmt"
	"os"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var createCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a milestone",
	Long: `Create a new milestone (version).

Examples:
  backlog milestone create --name "v2.0.0"
  backlog milestone create --name "Sprint 1" --start-date 2024-04-01 --due-date 2024-04-14
  backlog milestone create  # Interactive mode`,
	RunE: runCreate,
}

var (
	createName        string
	createDescription string
	createStartDate   string
	createDueDate     string
)

func init() {
	createCmd.Flags().StringVarP(&createName, "name", "n", "", "Milestone name (required)")
	createCmd.Flags().StringVarP(&createDescription, "description", "d", "", "Description")
	createCmd.Flags().StringVarP(&createStartDate, "start-date", "s", "", "Start date (YYYY-MM-DD)")
	createCmd.Flags().StringVarP(&createDueDate, "due-date", "D", "", "Release due date (YYYY-MM-DD)")
	cmdutil.AddDryRunFlag(createCmd)
}

func runCreate(c *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	if err := cmdutil.RequireProject(cfg); err != nil {
		return err
	}

	projectKey := cmdutil.GetCurrentProject(cfg)
	profile := cfg.CurrentProfile()
	interactive := ui.IsInteractiveInput()

	// 対話モード: 名前が未指定の場合
	if createName == "" {
		if !interactive {
			return cmdutil.NonInteractiveFlagError(
				"--name is required when not running interactively",
				"backlog milestone create",
				"Use --name <text> to create a milestone without prompts.",
			)
		}
		prompt := &survey.Input{
			Message: "Milestone name:",
		}
		if err := survey.AskOne(prompt, &createName, survey.WithValidator(survey.Required)); err != nil {
			return err
		}
	}

	// マイルストーン作成
	input := &api.CreateVersionInput{
		Name:           createName,
		Description:    createDescription,
		StartDate:      createStartDate,
		ReleaseDueDate: createDueDate,
	}

	if cmdutil.IsDryRun(c) {
		return cmdutil.OutputDryRun(os.Stdout, cmdutil.DryRunRequest{
			Method: "POST",
			Path:   "/api/v2/projects/" + projectKey + "/versions",
			Params: input,
		})
	}

	version, err := client.CreateVersion(c.Context(), projectKey, input)
	if err != nil {
		return fmt.Errorf("failed to create milestone: %w", err)
	}

	// 出力
	return cmdutil.OutputCreate(os.Stdout, profile, cmdutil.CreateOutput{
		Full: version,
		Minimal: cmdutil.NamedCreated{
			ID:      version.ID,
			Name:    version.Name,
			Created: true,
		},
		Text: func() error {
			fmt.Printf("%s Milestone created: %s (ID: %d)\n",
				ui.Green("✓"), version.Name, version.ID)
			return nil
		},
	})
}
