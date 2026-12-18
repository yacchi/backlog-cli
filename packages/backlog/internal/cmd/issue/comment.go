package issue

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/ui"
)

var commentCmd = &cobra.Command{
	Use:   "comment <issue-key>",
	Short: "Add or edit a comment on an issue",
	Long: `Add or edit a comment on an issue.

Without the body text supplied through flags, the command will interactively
prompt for the comment text.

An @name in the text that matches exactly one project member is converted to a
Backlog mention so that the member is notified. Use --no-mention-convert to post
the text unchanged.

Examples:
  # Add a comment using --body flag
  backlog issue comment PROJ-123 --body "This is fixed"
  backlog issue comment PROJ-123 -b "Quick fix applied"

  # Attach local file(s) to a new comment
  backlog issue comment PROJ-123 -b "See the log" --attach error.log
  backlog issue comment PROJ-123 -b "Related files" --attach a.png --attach b.log

  # Read comment from a file
  backlog issue comment PROJ-123 --body-file comment.txt

  # Read comment from standard input
  echo "Comment from stdin" | backlog issue comment PROJ-123 --body-file -

  # Open editor to write comment
  backlog issue comment PROJ-123 --editor

  # Edit an existing comment by ID
  backlog issue comment PROJ-123 --edit 12345 --body "Updated comment"
  backlog issue comment PROJ-123 --edit 12345 --editor

  # Edit your last comment on the issue
  backlog issue comment PROJ-123 --edit-last --body "Updated comment"
  backlog issue comment PROJ-123 --edit-last --editor`,
	Args: cobra.ExactArgs(1),
	RunE: runComment,
}

var (
	commentBody        string
	commentBodyFile    string
	commentEditor      bool
	editCommentID      int
	editLast           bool
	deleteLast         bool
	commentAttachFiles []string
)

func init() {
	commentCmd.Flags().StringVarP(&commentBody, "body", "b", "", "The comment body text")
	commentCmd.Flags().StringVarP(&commentBodyFile, "body-file", "F", "", "Read body text from file (use \"-\" to read from standard input)")
	commentCmd.Flags().BoolVarP(&commentEditor, "editor", "e", false, "Open editor to write the comment")
	commentCmd.Flags().IntVar(&editCommentID, "edit", 0, "Edit an existing comment by ID")
	commentCmd.Flags().BoolVar(&editLast, "edit-last", false, "Edit your last comment on the issue")
	commentCmd.Flags().BoolVar(&deleteLast, "delete-last", false, "Delete your last comment on the issue")
	commentCmd.Flags().StringArrayVar(&commentAttachFiles, "attach", nil, "Attach local file(s) by path (can be specified multiple times)")
	cmdutil.AddDryRunFlag(commentCmd)
	commentCmd.MarkFlagsMutuallyExclusive("edit", "edit-last", "delete-last")
	addNoMentionConvertFlag(commentCmd)
}

func runComment(c *cobra.Command, args []string) error {
	issueKey := args[0]

	// --attach は新規コメント追加時のみ対応（編集・削除では無効）
	if len(commentAttachFiles) > 0 && (deleteLast || editCommentID > 0 || editLast) {
		return fmt.Errorf("--attach can only be used when adding a new comment")
	}

	// 削除モードの判定
	if deleteLast {
		return runDeleteLastComment(c, issueKey)
	}

	// 編集モードの判定
	isEditMode := editCommentID > 0 || editLast

	if isEditMode {
		return runEditComment(c, issueKey)
	}

	return runAddComment(c, issueKey)
}

// runAddComment は新しいコメントを追加する
func runAddComment(c *cobra.Command, issueKey string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}
	interactive := ui.IsInteractiveInput()
	if !interactive && commentBody == "" && commentBodyFile == "" && !commentEditor && len(commentAttachFiles) == 0 {
		return cmdutil.NonInteractiveFlagError(
			"--body, --body-file, --editor, or --attach is required when not running interactively",
			"backlog issue comment",
			"Use --body <text>, --body-file <path>, --editor, or --attach <path> to add a comment without prompts.",
		)
	}

	// メッセージ取得
	var interactiveCommentInput func() (string, error)
	if interactive {
		interactiveCommentInput = func() (string, error) {
			return ui.Input("Comment:", "")
		}
	}
	message, err := cmdutil.ResolveBody(
		commentBody,
		commentBodyFile,
		commentEditor,
		openEditor,
		interactiveCommentInput,
	)
	if err != nil {
		return fmt.Errorf("failed to get comment: %w", err)
	}

	if message == "" && len(commentAttachFiles) == 0 {
		return fmt.Errorf("comment cannot be empty")
	}

	_, projectKey := cmdutil.ResolveIssueKey(issueKey, cmdutil.GetCurrentProject(cfg))
	message = convertMentions(c, client, projectKey, message)

	if cmdutil.IsDryRun(c) {
		req := cmdutil.DryRunRequest{
			Method: "POST",
			Path:   "/api/v2/issues/" + issueKey + "/comments",
			Params: map[string]any{"content": message},
		}
		if len(commentAttachFiles) > 0 {
			req.Notes = []string{"attachments not uploaded: " + strings.Join(commentAttachFiles, ", ")}
		}
		return cmdutil.OutputDryRun(c.OutOrStdout(), req)
	}

	// 添付ファイルのアップロード
	attachmentIDs, err := cmdutil.UploadFiles(c.Context(), client, commentAttachFiles)
	if err != nil {
		return err
	}

	comment, err := client.AddComment(c.Context(), issueKey, message, nil, attachmentIDs)
	if err != nil {
		return fmt.Errorf("failed to add comment: %w", err)
	}

	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(comment, profile.JSONFields, profile.JQ, profile.Template)
	default:
		ui.Success("Added comment #%d to %s", comment.ID, issueKey)
		url := fmt.Sprintf("https://%s/view/%s#comment-%d", profile.Space, issueKey, comment.ID)
		fmt.Printf("URL: %s\n", ui.Cyan(url))
		return nil
	}
}

// runEditComment は既存のコメントを編集する
func runEditComment(c *cobra.Command, issueKey string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	ctx := c.Context()
	var targetCommentID int

	if editLast {
		// 自分の最後のコメントを探す
		currentUser, err := client.GetCurrentUser(ctx)
		if err != nil {
			return fmt.Errorf("failed to get current user: %w", err)
		}

		comment, err := findMyLastComment(ctx, client, issueKey, currentUser.ID.Value)
		if err != nil {
			return err
		}
		targetCommentID = comment.ID
	} else {
		targetCommentID = editCommentID
	}

	// 編集対象のコメントを取得
	existingComment, err := client.GetComment(ctx, issueKey, targetCommentID)
	if err != nil {
		return fmt.Errorf("failed to get comment #%d: %w", targetCommentID, err)
	}

	// 新しいコンテンツを取得（エディタの場合は既存のコンテンツを初期値に）
	var message string
	if commentEditor {
		message, err = openEditor(existingComment.Content)
		if err != nil {
			return fmt.Errorf("failed to open editor: %w", err)
		}
	} else {
		if !ui.IsInteractiveInput() && commentBody == "" && commentBodyFile == "" {
			return cmdutil.NonInteractiveFlagError(
				"--body or --body-file is required when not running interactively",
				"backlog issue comment",
				"Use --body <text>, --body-file <path>, or --editor when editing a comment without prompts.",
			)
		}
		var interactiveCommentInput func() (string, error)
		if ui.IsInteractiveInput() {
			interactiveCommentInput = func() (string, error) {
				return ui.Input("New comment:", existingComment.Content)
			}
		}
		message, err = cmdutil.ResolveBody(
			commentBody,
			commentBodyFile,
			false,
			nil,
			interactiveCommentInput,
		)
		if err != nil {
			return fmt.Errorf("failed to get comment: %w", err)
		}
	}

	if message == "" {
		return fmt.Errorf("comment cannot be empty")
	}

	_, projectKey := cmdutil.ResolveIssueKey(issueKey, cmdutil.GetCurrentProject(cfg))
	message = convertMentions(c, client, projectKey, message)

	// 変更がない場合はスキップ
	if message == existingComment.Content {
		ui.Warning("No changes made to comment #%d", targetCommentID)
		return nil
	}

	if cmdutil.IsDryRun(c) {
		return cmdutil.OutputDryRun(c.OutOrStdout(), cmdutil.DryRunRequest{
			Method: "PATCH",
			Path:   fmt.Sprintf("/api/v2/issues/%s/comments/%d", issueKey, targetCommentID),
			Params: map[string]any{"content": message},
		})
	}

	// コメントを更新
	comment, err := client.UpdateComment(ctx, issueKey, targetCommentID, message)
	if err != nil {
		return fmt.Errorf("failed to update comment #%d: %w", targetCommentID, err)
	}

	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(comment, profile.JSONFields, profile.JQ, profile.Template)
	default:
		ui.Success("Updated comment #%d on %s", comment.ID, issueKey)
		url := fmt.Sprintf("https://%s/view/%s#comment-%d", profile.Space, issueKey, comment.ID)
		fmt.Printf("URL: %s\n", ui.Cyan(url))
		return nil
	}
}

// findMyLastComment は指定されたユーザーの最後のコメントを探す
func findMyLastComment(ctx context.Context, client *api.Client, issueKey string, myUserID int) (*api.Comment, error) {
	comments, err := client.GetComments(ctx, issueKey, &api.CommentListOptions{
		Count: 100,
		Order: "desc",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get comments: %w", err)
	}

	for i := range comments {
		if comments[i].CreatedUser.ID == myUserID {
			return &comments[i], nil
		}
	}

	return nil, fmt.Errorf("no comments found by you on issue %s", issueKey)
}

// runDeleteLastComment は自分の最後のコメントを削除する
func runDeleteLastComment(c *cobra.Command, issueKey string) error {
	client, cfg, err := cmdutil.GetAPIClient(c)
	if err != nil {
		return err
	}

	ctx := c.Context()

	// 自分の最後のコメントを探す
	currentUser, err := client.GetCurrentUser(ctx)
	if err != nil {
		return fmt.Errorf("failed to get current user: %w", err)
	}

	comment, err := findMyLastComment(ctx, client, issueKey, currentUser.ID.Value)
	if err != nil {
		return err
	}

	if cmdutil.IsDryRun(c) {
		return cmdutil.OutputDryRun(c.OutOrStdout(), cmdutil.DryRunRequest{
			Method: "DELETE",
			Path:   fmt.Sprintf("/api/v2/issues/%s/comments/%d", issueKey, comment.ID),
			Target: map[string]any{"id": comment.ID, "content": comment.Content},
		})
	}

	// 確認プロンプト
	if !cmdutil.SkipConfirmation(c) {
		if !ui.IsInteractiveInput() {
			return cmdutil.NonInteractiveFlagError(
				"--yes is required when not running interactively",
				"backlog issue comment --delete",
				"Use --yes to skip the confirmation prompt.",
			)
		}
		// コメント内容を表示
		fmt.Printf("Comment #%d:\n", comment.ID)
		content := comment.Content
		runes := []rune(content)
		if len(runes) > 100 {
			content = string(runes[:100]) + "..."
		}
		fmt.Printf("  %s\n\n", content)

		confirmed, err := ui.Confirm("Delete this comment?", false)
		if err != nil {
			return fmt.Errorf("failed to confirm: %w", err)
		}
		if !confirmed {
			fmt.Println("Cancelled")
			return nil
		}
	}

	// コメントを削除
	deletedComment, err := client.DeleteComment(ctx, issueKey, comment.ID)
	if err != nil {
		return fmt.Errorf("failed to delete comment #%d: %w", comment.ID, err)
	}

	profile := cfg.CurrentProfile()
	switch profile.Output {
	case "json":
		return cmdutil.OutputJSONFromProfile(deletedComment, profile.JSONFields, profile.JQ, profile.Template)
	default:
		ui.Success("Deleted comment #%d from %s", comment.ID, issueKey)
		return nil
	}
}
