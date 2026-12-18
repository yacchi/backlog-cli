package issue

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var closeCmd = &cobra.Command{
	Use:   "close <issue-key>",
	Short: "Close an issue",
	Long: `Close an issue by changing its status to "Closed".

An @name in the --comment text that matches exactly one project member is
converted to a Backlog mention so that the member is notified. Use
--no-mention-convert to post the comment unchanged.

Examples:
  backlog issue close PROJ-123
  backlog issue close PROJ-123 --resolution 0
  backlog issue close PROJ-123 --comment "Fixed in v1.2"`,
	Args: cobra.ExactArgs(1),
	RunE: runClose,
}

var (
	closeResolutionID int
	closeComment      string
)

func init() {
	closeCmd.Flags().IntVar(&closeResolutionID, "resolution", 0, "Resolution ID")
	closeCmd.Flags().StringVarP(&closeComment, "comment", "c", "", "Comment to add")
	addNoMentionConvertFlag(closeCmd)
	cmdutil.AddDryRunFlag(closeCmd)
}

func runClose(c *cobra.Command, args []string) error {
	issueKey := args[0]

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	// 現在の課題を取得
	ctx := c.Context()
	issue, err := client.GetIssue(ctx, issueKey)
	if err != nil {
		return fmt.Errorf("failed to get issue: %w", err)
	}

	// プロジェクトのステータスを取得してCloseステータスを探す
	statuses, err := client.GetStatuses(ctx, strconv.Itoa(issue.ProjectId.Value))
	if err != nil {
		return fmt.Errorf("failed to get statuses: %w", err)
	}

	var closedStatusID int
	for _, s := range statuses {
		// "完了" または "Closed" を探す
		if s.Name == "完了" || s.Name == "Closed" || s.Name == "Done" {
			closedStatusID = s.ID
			break
		}
	}

	if closedStatusID == 0 {
		// 見つからない場合は最後のステータスを使用
		if len(statuses) > 0 {
			closedStatusID = statuses[len(statuses)-1].ID
		} else {
			return fmt.Errorf("could not find closed status")
		}
	}

	input := &api.UpdateIssueInput{
		StatusID: &closedStatusID,
	}

	if closeResolutionID > 0 {
		input.ResolutionID = &closeResolutionID
	}
	if closeComment != "" {
		_, projectKey := cmdutil.ResolveIssueKey(issueKey, cmdutil.GetCurrentProject(cfg))
		comment := convertMentions(c, client, projectKey, closeComment)
		input.Comment = &comment
	}

	if cmdutil.IsDryRun(c) {
		return cmdutil.OutputDryRun(c.OutOrStdout(), cmdutil.DryRunRequest{
			Method: "PATCH",
			Path:   "/api/v2/issues/" + issueKey,
			Params: input,
		})
	}

	issue, err = client.UpdateIssue(ctx, issueKey, input)
	if err != nil {
		return fmt.Errorf("failed to close issue: %w", err)
	}

	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(issue, profile.JSONFields, profile.JQ, profile.Template)
	default:
		ui.Success("Closed %s", issue.IssueKey.Value)
		url := fmt.Sprintf("https://%s/view/%s", profile.Space, issue.IssueKey.Value)
		fmt.Printf("URL: %s\n", ui.Cyan(url))
		return nil
	}
}
