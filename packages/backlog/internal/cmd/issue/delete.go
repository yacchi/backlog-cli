package issue

import (
	"fmt"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var deleteCmd = &cobra.Command{
	Use:   "delete <issue-key>",
	Short: "Delete an issue",
	Long: `Delete an issue permanently.

This action cannot be undone. You must have administrator or project administrator permissions.

Examples:
  backlog issue delete PROJ-123
  backlog issue delete PROJ-123 --yes  # Skip confirmation`,
	Args: cobra.ExactArgs(1),
	RunE: runDelete,
}

func init() {
	cmdutil.AddDryRunFlag(deleteCmd)
}

func runDelete(c *cobra.Command, args []string) error {
	issueKey := args[0]

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	ctx := c.Context()

	// まず課題が存在するか確認
	issue, err := client.GetIssue(ctx, issueKey)
	if err != nil {
		return fmt.Errorf("failed to get issue: %w", err)
	}

	if cmdutil.IsDryRun(c) {
		return cmdutil.OutputDryRun(c.OutOrStdout(), cmdutil.DryRunRequest{
			Method: "DELETE",
			Path:   "/api/v2/issues/" + issueKey,
			Target: map[string]any{
				"issueKey": issue.IssueKey.Value,
				"summary":  issue.Summary.Value,
			},
		})
	}

	// 確認プロンプト
	if !cmdutil.SkipConfirmation(c) {
		if !ui.IsInteractiveInput() {
			return cmdutil.NonInteractiveFlagError(
				"--yes is required when not running interactively",
				"backlog issue delete",
				"Use --yes to skip the confirmation prompt.",
			)
		}
		var confirm bool
		prompt := &survey.Confirm{
			Message: fmt.Sprintf("Are you sure you want to delete %s: %s?", issue.IssueKey.Value, issue.Summary.Value),
			Default: false,
		}
		if err := survey.AskOne(prompt, &confirm); err != nil {
			return err
		}
		if !confirm {
			fmt.Println("Aborted")
			return nil
		}
	}

	// 課題を削除
	deletedIssue, err := client.DeleteIssue(ctx, issueKey)
	if err != nil {
		return fmt.Errorf("failed to delete issue: %w", err)
	}

	// 出力
	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(deletedIssue, profile.JSONFields, profile.JQ, profile.Template)
	default:
		ui.Success("Deleted %s: %s", deletedIssue.IssueKey.Value, deletedIssue.Summary.Value)
		return nil
	}
}
