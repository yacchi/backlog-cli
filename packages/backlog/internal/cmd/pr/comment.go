package pr

import (
	"fmt"
	"os"
	"strconv"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/mention"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var commentCmd = &cobra.Command{
	Use:   "comment <pr-number>",
	Short: "Add a comment to a pull request",
	Long: `Add a comment to a pull request.

Mentions: @userId or @name matching exactly one project member is converted to <@U{id}> so Backlog notifies them (disable with --no-mention-convert).

Examples:
  # Add a comment with body
  backlog pr comment 123 --repo myrepo --body "LGTM!"

  # Read comment from file
  backlog pr comment 123 --repo myrepo --body-file review.md

  # Read comment from stdin
  cat comment.md | backlog pr comment 123 --repo myrepo --body-file -

  # Interactive mode
  backlog pr comment 123 --repo myrepo`,
	Args: cobra.ExactArgs(1),
	RunE: runComment,
}

var (
	commentRepo             string
	commentBody             string
	commentBodyFile         string
	commentNoMentionConvert bool
)

func init() {
	commentCmd.Flags().StringVarP(&commentRepo, "repo", "R", "", "Repository name (required)")
	commentCmd.Flags().StringVarP(&commentBody, "body", "b", "", "Comment body")
	commentCmd.Flags().StringVarP(&commentBodyFile, "body-file", "F", "", "Read body text from file (use \"-\" to read from standard input)")
	commentCmd.Flags().BoolVar(&commentNoMentionConvert, "no-mention-convert", false, "Do not convert @userId / @name to Backlog mention syntax <@U{id}>")
	_ = commentCmd.MarkFlagRequired("repo")
}

func runComment(c *cobra.Command, args []string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	if err := cmdutil.RequireProject(cfg); err != nil {
		return err
	}

	prNumber, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid pull request number: %s", args[0])
	}

	projectKey := cmdutil.GetCurrentProject(cfg)
	profile := cfg.CurrentProfile()
	interactive := ui.IsInteractiveInput()

	if !interactive && commentBody == "" && commentBodyFile == "" {
		return cmdutil.NonInteractiveFlagError(
			"--body or --body-file is required when not running interactively",
			"backlog pr comment",
			"Use --body <text> or --body-file <path> to add a comment without prompts.",
		)
	}

	// body解決: body > body-file > interactive
	var interactiveBodyInput func() (string, error)
	if interactive {
		interactiveBodyInput = func() (string, error) {
			var body string
			prompt := &survey.Multiline{
				Message: "Comment body:",
			}
			if err := survey.AskOne(prompt, &body, survey.WithValidator(survey.Required)); err != nil {
				return "", err
			}
			return body, nil
		}
	}
	commentBody, err = cmdutil.ResolveBody(
		commentBody,
		commentBodyFile,
		false,
		nil,
		interactiveBodyInput,
	)
	if err != nil {
		return fmt.Errorf("failed to get comment body: %w", err)
	}

	if !commentNoMentionConvert {
		commentBody = mention.Apply(c.Context(), client, projectKey, commentBody, os.Stderr)
	}

	// コメント追加
	input := &api.AddPRCommentInput{
		Content: commentBody,
	}

	comment, err := client.AddPullRequestComment(c.Context(), projectKey, commentRepo, prNumber, input)
	if err != nil {
		return fmt.Errorf("failed to add comment: %w", err)
	}

	// 出力
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(comment, profile.JSONFields, profile.JQ, profile.Template)
	default:
		fmt.Printf("%s Comment added to PR #%d\n", ui.Green("✓"), prNumber)
		url := fmt.Sprintf("https://%s/git/%s/%s/pullRequests/%d#comment-%d",
			profile.Space, projectKey, commentRepo, prNumber, comment.ID)
		fmt.Printf("URL: %s\n", ui.Cyan(url))
		return nil
	}
}
