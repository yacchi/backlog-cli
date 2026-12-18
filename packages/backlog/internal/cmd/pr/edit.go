package pr

import (
	"fmt"
	"os"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/mention"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var editCmd = &cobra.Command{
	Use:   "edit <number>",
	Short: "Edit a pull request",
	Long: `Edit an existing pull request.

Mentions: @userId or @name matching exactly one project member is converted to <@U{id}> so Backlog notifies them (disable with --no-mention-convert).

Examples:
  backlog pr edit 123 --repo myrepo --title "New title"
  backlog pr edit 123 --repo myrepo --body "Updated description"
  backlog pr edit 123 --repo myrepo --body-file description.md
  cat desc.md | backlog pr edit 123 --repo myrepo --body-file -
  backlog pr edit 123 --repo myrepo --assignee 12345`,
	Args: cobra.ExactArgs(1),
	RunE: runEdit,
}

var (
	editRepo             string
	editTitle            string
	editBody             string
	editBodyFile         string
	editAssignee         string
	editIssueID          int
	editNoMentionConvert bool
)

func init() {
	editCmd.Flags().StringVarP(&editRepo, "repo", "R", "", "Repository name (required)")
	editCmd.Flags().StringVarP(&editTitle, "title", "t", "", "New title (summary)")
	editCmd.Flags().StringVarP(&editBody, "body", "b", "", "New description")
	editCmd.Flags().StringVarP(&editBodyFile, "body-file", "F", "", "Read body text from file (use \"-\" to read from standard input)")
	editCmd.Flags().StringVar(&editAssignee, "assignee", "", "Assignee (user ID, userId, display name, or @me)")
	editCmd.Flags().IntVar(&editIssueID, "issue", 0, "Related issue ID")
	editCmd.Flags().BoolVar(&editNoMentionConvert, "no-mention-convert", false, "Do not convert @userId / @name to Backlog mention syntax <@U{id}>")
	_ = editCmd.MarkFlagRequired("repo")
}

func runEdit(c *cobra.Command, args []string) error {
	number, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid pull request number: %s", args[0])
	}

	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	if err := cmdutil.RequireProject(cfg); err != nil {
		return err
	}

	profile := cfg.CurrentProfile()
	projectKey := cmdutil.GetCurrentProject(cfg)

	// 更新入力を構築
	input := &api.UpdatePullRequestInput{}
	hasChanges := false

	if c.Flags().Changed("title") {
		input.Summary = &editTitle
		hasChanges = true
	}
	if c.Flags().Changed("body") || editBodyFile != "" {
		body, err := cmdutil.ResolveBody(editBody, editBodyFile, false, nil, nil)
		if err != nil {
			return fmt.Errorf("failed to read body: %w", err)
		}
		if body != "" {
			if !editNoMentionConvert {
				body = mention.Apply(c.Context(), client, projectKey, body, os.Stderr)
			}
			input.Description = &body
			hasChanges = true
		}
	}
	if c.Flags().Changed("assignee") {
		assigneeID, err := cmdutil.ResolveProjectAssigneeID(c.Context(), client, projectKey, editAssignee)
		if err != nil {
			return fmt.Errorf("failed to resolve assignee: %w", err)
		}
		input.AssigneeID = &assigneeID
		hasChanges = true
	}
	if c.Flags().Changed("issue") {
		input.IssueID = &editIssueID
		hasChanges = true
	}

	if !hasChanges {
		return fmt.Errorf("no changes specified. Use --title, --body, --body-file, --assignee, or --issue")
	}

	// 更新実行
	pr, err := client.UpdatePullRequest(c.Context(), projectKey, editRepo, number, input)
	if err != nil {
		return fmt.Errorf("failed to update pull request: %w", err)
	}

	// 出力
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(pr, profile.JSONFields, profile.JQ, profile.Template)
	default:
		fmt.Printf("%s Pull request updated: #%d %s\n",
			ui.Green("✓"), pr.Number, pr.Summary)
		return nil
	}
}
